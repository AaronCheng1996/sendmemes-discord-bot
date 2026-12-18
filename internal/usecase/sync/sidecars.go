package sync

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
)

// Why a sidecar file has no content. Only a failed read is retried while the
// file stays the same; the other two would only fail again.
const (
	sidecarTooLarge   = "larger than 64 KiB, so its content is not kept"
	sidecarNotText    = "not UTF-8 text, so its content is not kept"
	sidecarReadFailed = "read failed: "
	maxSidecarError   = 300
	// utf8BOM is dropped from a file's start: editors on Windows add one,
	// and JSON parsers refuse it.
	utf8BOM = "\uFEFF"
)

// partitionEntries splits a walk into media and the sidecar files the
// patterns name. Every other file is dropped here.
func partitionEntries(entries []repo.MediaEntry, patterns []string) (media, sidecars []repo.MediaEntry) {
	media = make([]repo.MediaEntry, 0, len(entries))

	for i := range entries {
		switch {
		case entries[i].Kind != entity.MediaKindFile:
			media = append(media, entries[i])
		case entity.MatchesSidecar(entries[i].Name, patterns):
			sidecars = append(sidecars, entries[i])
		}
	}

	return media, sidecars
}

// sidecarsByAlbum buckets sidecar files by the album they belong to.
func sidecarsByAlbum(entries []repo.MediaEntry) map[string][]repo.MediaEntry {
	out := make(map[string][]repo.MediaEntry)
	for i := range entries {
		name := entries[i].ParentFolderName
		out[name] = append(out[name], entries[i])
	}

	return out
}

// syncSidecars reconciles one album's sidecar files with the walk and
// returns the names of those that changed or went away. An album.json that
// changed is applied to the album, which album points to on return.
//
// A file is read only when the source says it changed (or a read failed
// last time), so an unchanged library costs one lookup per file.
func (uc *UseCase) syncSidecars(ctx context.Context, album *entity.Album, entries []repo.MediaEntry) ([]string, error) {
	if uc.files == nil {
		return nil, nil
	}

	ids := make([]int64, 0, len(entries))
	manifestSeen := false

	var changed []string

	for i := range entries {
		e := &entries[i]
		ids = append(ids, e.FileID)

		f, isNew, err := uc.syncSidecar(ctx, album, e)
		if err != nil {
			return changed, err
		}

		if !isNew {
			continue
		}

		changed = append(changed, e.Name)

		// Two folders sharing a name make one album; the first one's
		// album.json is the album's.
		if strings.EqualFold(e.Name, entity.AlbumManifestName) && !manifestSeen {
			manifestSeen = true

			if aerr := uc.applyManifest(ctx, album, &f); aerr != nil {
				return changed, aerr
			}
		}
	}

	removed, err := uc.files.SoftDeleteNotIn(ctx, album.ID, uc.sourceName, ids)
	if err != nil {
		return changed, fmt.Errorf("SyncUseCase - syncSidecars - SoftDeleteNotIn album %q: %w", album.Name, err)
	}

	return append(changed, removed...), nil
}

// syncSidecar brings one file's row up to date. It reports whether the
// file is new to the album or its content changed.
func (uc *UseCase) syncSidecar(ctx context.Context, album *entity.Album, e *repo.MediaEntry) (entity.AlbumFile, bool, error) {
	prev, found, err := uc.files.Find(ctx, uc.sourceName, e.FileID)
	if err != nil {
		return entity.AlbumFile{}, false, fmt.Errorf("SyncUseCase - syncSidecar - Find %q: %w", e.Name, err)
	}

	placed := found && prev.DeletedAt == nil && prev.AlbumID == album.ID && prev.Name == e.Name
	if placed && upToDate(&prev, e) {
		return prev, false, nil
	}

	f := entity.AlbumFile{
		AlbumID: album.ID,
		Source:  uc.sourceName,
		FileID:  e.FileID,
		Name:    e.Name,
		Size:    e.Size,
		Version: e.Version,
	}
	f.Content, f.Error = uc.readSidecar(ctx, album, e)

	if err = uc.files.Upsert(ctx, f); err != nil {
		return entity.AlbumFile{}, false, fmt.Errorf("SyncUseCase - syncSidecar - Upsert %q: %w", e.Name, err)
	}

	return f, !placed || !sameContent(&prev, &f), nil
}

// upToDate reports whether a stored file needs no new read: the source
// vouches the file is the same, and the last read did not fail.
func upToDate(prev *entity.AlbumFile, e *repo.MediaEntry) bool {
	return e.Version != "" && prev.Version == e.Version && prev.Size == e.Size &&
		!strings.HasPrefix(prev.Error, sidecarReadFailed)
}

// readSidecar fetches a file's text, or says why there is none.
func (uc *UseCase) readSidecar(ctx context.Context, album *entity.Album, e *repo.MediaEntry) (content *string, problem string) {
	if e.Size > entity.MaxAlbumFileBytes {
		return nil, sidecarTooLarge
	}

	stream, err := uc.source.OpenMedia(ctx, entity.Image{
		FileID:    e.FileID,
		URL:       e.Name,
		Source:    uc.sourceName,
		AlbumName: album.Name,
	}, entity.MediaVariantOriginal, "")
	if err != nil {
		return nil, readFailed(err)
	}
	defer stream.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(stream.Body, entity.MaxAlbumFileBytes+1))
	if err != nil {
		return nil, readFailed(err)
	}

	if len(raw) > entity.MaxAlbumFileBytes {
		return nil, sidecarTooLarge
	}

	raw = bytes.TrimPrefix(raw, []byte(utf8BOM))
	if !utf8.Valid(raw) {
		return nil, sidecarNotText
	}

	text := string(raw)

	return &text, ""
}

// readFailed is the stored error for a read that failed, cut to size.
func readFailed(err error) string {
	msg := sidecarReadFailed + err.Error()
	if len(msg) > maxSidecarError {
		msg = msg[:maxSidecarError]
	}

	return strings.ToValidUTF8(msg, "")
}

// sameContent reports whether two versions of a file read the same.
func sameContent(a, b *entity.AlbumFile) bool {
	if a.Error != b.Error || (a.Content == nil) != (b.Content == nil) {
		return false
	}

	return a.Content == nil || *a.Content == *b.Content
}

// applyManifest applies an album.json to its album: its display, and its
// attributes merged over the album's own. A file that cannot be applied
// keeps the album as it was and records why on the file's row, where the
// dashboard shows it.
func (uc *UseCase) applyManifest(ctx context.Context, album *entity.Album, f *entity.AlbumFile) error {
	if f.Content == nil {
		return nil
	}

	m, err := entity.ParseAlbumManifest(*f.Content)
	if err == nil && m.Display == nil && m.Attributes == nil {
		return nil
	}

	edit := entity.AlbumEdit{
		Name:           album.Name,
		SendMode:       album.SendMode,
		SendConfigJSON: album.SendConfigJSON,
		Display:        m.Display,
	}

	if err == nil && m.Attributes != nil {
		edit.Attributes, err = entity.MergeAlbumAttributes(album.Attributes, m.Attributes)
	}

	if err != nil {
		f.Error = err.Error()
		if uerr := uc.files.Upsert(ctx, *f); uerr != nil {
			return fmt.Errorf("SyncUseCase - applyManifest - Upsert: %w", uerr)
		}

		return nil
	}

	updated, err := uc.albums.Update(ctx, album.ID, edit)
	if err != nil {
		return fmt.Errorf("SyncUseCase - applyManifest - albums.Update %q: %w", album.Name, err)
	}

	*album = updated

	return nil
}
