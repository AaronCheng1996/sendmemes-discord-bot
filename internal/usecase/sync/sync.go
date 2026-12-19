// Package sync implements the pCloud image synchronization use case.
package sync

import (
	"context"
	"fmt"
	"sort"

	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/entity"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/repo"
	"github.com/AaronCheng1996/sendmemes-discord-bot/internal/usecase"
)

const (
	// maxEventFileNames caps how many discovered file names are sampled per event.
	maxEventFileNames = 10
	// maxEventMedia caps how many new media records are carried in-memory per
	// event for the Discord notifier (bounds message size / memory).
	maxEventMedia = 50
)

// UseCase synchronizes a media source's file tree with the database.
type UseCase struct {
	source      repo.MediaSource
	sourceName  string // one of entity.ManagedMediaSources; stamped on synced images
	albums      repo.AlbumsRepo
	images      repo.ImagesRepo
	events      repo.SyncEventsRepo
	defaultMode entity.AlbumSendMode // send_mode for albums created during sync
	publisher   usecase.EventPublisher
	files       repo.AlbumFilesRepo
	settings    settingsReader
}

// settingsReader is where a sync reads the options it follows.
type settingsReader interface {
	Get(ctx context.Context) (entity.AppSettings, error)
}

// SetPublisher has every sync's outcome published as events. Until it is
// called nothing is published.
func (uc *UseCase) SetPublisher(p usecase.EventPublisher) { uc.publisher = p }

// SetAlbumFiles has a sync keep albums' sidecar files. Until it is called
// files other than pictures and videos are ignored.
func (uc *UseCase) SetAlbumFiles(files repo.AlbumFilesRepo) { uc.files = files }

// SetSettings has a sync follow the sidecar_files and album_merge_paths
// options. Until it is called both keep their defaults.
func (uc *UseCase) SetSettings(s settingsReader) { uc.settings = s }

// options reads the options a sync follows.
func (uc *UseCase) options(ctx context.Context) (entity.AppOptions, error) {
	if uc.settings == nil {
		return entity.AppOptions{}, nil
	}

	s, err := uc.settings.Get(ctx)
	if err != nil {
		return entity.AppOptions{}, fmt.Errorf("SyncUseCase - SyncImages - settings.Get: %w", err)
	}

	return s.Options, nil
}

// New creates a new sync use case. defaultMode is the send_mode assigned to
// albums newly created during a sync (existing albums keep their stored mode).
// sourceName identifies source (one of entity.ManagedMediaSources) and
// is stamped on every synced image's Source field, and used to scope pruning
// to rows owned by this source.
func New(source repo.MediaSource, sourceName string, albums repo.AlbumsRepo, images repo.ImagesRepo, events repo.SyncEventsRepo, defaultMode entity.AlbumSendMode) *UseCase {
	return &UseCase{
		source:      source,
		sourceName:  sourceName,
		albums:      albums,
		images:      images,
		events:      events,
		defaultMode: defaultMode,
	}
}

// albumGroup collects the files one walked folder contributed, so an album is
// resolved once per run rather than once per file. Folders are keyed by name
// (the album's identity); folderID is the id of the first file's parent, which
// only differs between files when two folders share a name and therefore merge
// into one album anyway.
type albumGroup struct {
	name     string
	folderID int64
	path     string
	entries  []repo.MediaEntry
}

// albumSyncStats accumulates one album's counters for one run: what the walk
// added, and what it took away.
type albumSyncStats struct {
	albumID int
	// albumPath is the album's source path, carried onto every event so the
	// notifier can match a rule's path filter without a second lookup.
	albumPath   string
	created     bool
	renamedFrom string
	// vanished marks an album whose folder was not in this walk at all, as
	// opposed to one that merely lost some files.
	vanished bool
	// filesChanged names the sidecar files that came, changed or went.
	filesChanged  []string
	newImages     int
	newVideos     int
	fileNames     []string
	newMedia      []entity.Image
	removedImages int
	removedVideos int
	removedNames  []string
	// replaced* count the files that took over a gone file's row because
	// they share its name up to the extension (see adoptReplacements).
	replacedImages int
	replacedVideos int
	replacedNames  []string
}

// SyncImages fetches the full source folder tree and reconciles it with the database:
//  1. Group the walked files by folder, then resolve each folder to its album
//     (following a rename by folder id) and upsert every file row.
//  2. Soft-delete the rows for files the folder no longer holds, except that
//     a gone file whose name, up to the extension, one new file now has hands
//     its row to that file: a GIF converted to WebP keeps its id and is
//     neither announced as new nor reported as removed.
//  3. Detect cover images (filename matches cover.* or _cover.*) and update album.has_cover.
//  4. Bring the album's sidecar files up to date, applying a changed album.json.
//  5. Flag the albums whose folder disappeared and soft-delete their files too.
//  6. Record one sync event per album that changed. Events describing new
//     content go to report.Events (deliverable to Discord); removals and renames
//     go to report.Notices, which is for the activity log only. InitialImport is
//     set when the database had no albums before this run, so callers can
//     suppress notifications on first import.
//
// Folders below an album_merge_paths entry are filed under that folder's
// album first (applyMergePaths), and only the files sidecar_files names are
// kept besides pictures and videos.
//
// Nothing here deletes a row. Both an album and a file are retired by a flag, so
// a folder that is moved away and comes back recovers on its own.
func (uc *UseCase) SyncImages(ctx context.Context) (entity.SyncReport, error) {
	// Missing albums count too: the question is whether this database has ever
	// been populated, not whether its folders are all still there.
	priorAlbums, err := uc.albums.Count(ctx, repo.AlbumAdminListQuery{IncludeMissing: true})
	if err != nil {
		return entity.SyncReport{}, fmt.Errorf("SyncUseCase - SyncImages - albums.Count: %w", err)
	}
	report := entity.SyncReport{InitialImport: priorAlbums == 0}

	opts, err := uc.options(ctx)
	if err != nil {
		return report, err
	}

	entries, err := uc.source.ListMedia(ctx)
	if err != nil {
		return report, fmt.Errorf("SyncUseCase - SyncImages - ListMedia: %w", err)
	}

	media, sidecars := partitionEntries(entries, opts.Sidecars())
	media = applyMergePaths(media, opts.AlbumMergePaths)
	filesByAlbum := sidecarsByAlbum(applyMergePaths(sidecars, opts.AlbumMergePaths))

	groups := groupByFolder(media)
	stats := make(map[string]*albumSyncStats, len(groups))
	seen := make([]string, 0, len(groups))

	for _, group := range groups {
		st, gerr := uc.syncGroup(ctx, group, filesByAlbum[group.name])
		if gerr != nil {
			return report, gerr
		}
		stats[group.name] = st
		seen = append(seen, group.name)
	}

	// Reconcile the missing flag: albums seen this run are cleared, albums that
	// vanished are marked (never deleted, so ratings and send config survive a
	// folder being moved away and back).
	//
	// Safety valve: a run that found nothing at all is far more likely to mean a
	// broken source, a wrong root ID or an auth problem than the user emptying
	// every folder, so skip the pass entirely rather than mark everything.
	// (A source error already aborts above; this covers "succeeded but empty".)
	// Sidecar files do not count: a library of nothing but album.json files
	// is as suspect as an empty one.
	if len(media) == 0 {
		report.EmptyScan = true
	} else if merr := uc.reconcileMissing(ctx, &report, seen, stats); merr != nil {
		return report, merr
	}

	if rerr := uc.recordEvents(ctx, &report, stats); rerr != nil {
		return report, rerr
	}
	uc.publish(ctx, &report, filesUpdated(stats))
	return report, nil
}

// reconcileMissing clears the missing flag of the albums seen this run and
// sets it on the rest, retiring their files.
func (uc *UseCase) reconcileMissing(ctx context.Context, report *entity.SyncReport, seen []string, stats map[string]*albumSyncStats) error {
	if err := uc.albums.ClearMissing(ctx, seen); err != nil {
		return fmt.Errorf("SyncUseCase - SyncImages - ClearMissing: %w", err)
	}
	marked, err := uc.albums.MarkMissingExcept(ctx, seen)
	if err != nil {
		return fmt.Errorf("SyncUseCase - SyncImages - MarkMissingExcept: %w", err)
	}
	sort.Slice(marked, func(i, j int) bool { return marked[i].Name < marked[j].Name })

	for i := range marked {
		report.MissingAlbums = append(report.MissingAlbums, marked[i].Name)

		st, rerr := uc.retireAlbum(ctx, &marked[i])
		if rerr != nil {
			return rerr
		}
		stats[marked[i].Name] = st
	}
	return nil
}

// retireAlbum retires the files of an album whose folder is gone: they are
// as unreachable as the ones pruned out of a folder that survived, so they
// go the same way.
func (uc *UseCase) retireAlbum(ctx context.Context, album *entity.Album) (*albumSyncStats, error) {
	removed, err := uc.images.SoftDeleteByAlbum(ctx, album.ID, uc.sourceName)
	if err != nil {
		return nil, fmt.Errorf("SyncUseCase - SyncImages - SoftDeleteByAlbum %q: %w", album.Name, err)
	}
	st := &albumSyncStats{albumID: album.ID, vanished: true}
	st.countRemoved(removed)

	if uc.files != nil {
		if _, err = uc.files.SoftDeleteNotIn(ctx, album.ID, uc.sourceName, nil); err != nil {
			return nil, fmt.Errorf("SyncUseCase - SyncImages - retire files of %q: %w", album.Name, err)
		}
	}
	return st, nil
}

// filesUpdated lists, in album name order, the albums whose sidecar files
// changed, as the album.updated events that tell a viewer to look again.
func filesUpdated(stats map[string]*albumSyncStats) []entity.AlbumEventData {
	var out []entity.AlbumEventData
	for name, st := range stats {
		if len(st.filesChanged) > 0 && !st.vanished {
			out = append(out, entity.AlbumEventData{AlbumID: st.albumID, AlbumName: name, FileNames: st.filesChanged})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AlbumName < out[j].AlbumName })
	return out
}

// publish tells webhooks and feeds what this sync changed: one event per
// album event it recorded, an album.updated per album whose sidecar files
// changed, then sync.finished. A sync that changed nothing publishes nothing
// (run.finished already says it ran). The first import of a library
// publishes only sync.finished, for the same reason it posts nothing to
// Discord: a few thousand "new album" events would be noise.
func (uc *UseCase) publish(ctx context.Context, report *entity.SyncReport, updated []entity.AlbumEventData) {
	if uc.publisher == nil {
		return
	}

	uc.publishUpdated(ctx, report, updated)
	created, changed := 0, len(updated)
	all := append(append([]entity.SyncEvent{}, report.Events...), report.Notices...)

	for i := range all {
		ev := &all[i]

		typ, ok := entity.SyncEventType(ev.EventType)
		if !ok {
			continue
		}

		if typ == entity.EventAlbumCreated {
			created++
		} else {
			changed++
		}

		if report.InitialImport {
			continue
		}

		uc.publisher.Publish(ctx, typ, entity.AlbumEventData{
			AlbumID: ev.AlbumID, AlbumName: ev.AlbumName,
			NewImages: ev.NewImages, NewVideos: ev.NewVideos,
			RemovedImages: ev.RemovedImages, RemovedVideos: ev.RemovedVideos,
			PreviousName: ev.PreviousName, FileNames: ev.FileNames,
		})
	}

	if created+changed == 0 && !report.InitialImport && !report.EmptyScan {
		return
	}

	uc.publisher.Publish(ctx, entity.EventSyncFinished, map[string]any{
		"initial_import": report.InitialImport,
		"albums_created": created,
		"albums_changed": changed,
		"missing_albums": len(report.MissingAlbums),
		"empty_scan":     report.EmptyScan,
	})
}

// publishUpdated publishes album.updated for each album whose sidecar files
// changed, except on a library's first import.
func (uc *UseCase) publishUpdated(ctx context.Context, report *entity.SyncReport, updated []entity.AlbumEventData) {
	if report.InitialImport {
		return
	}
	for i := range updated {
		uc.publisher.Publish(ctx, entity.EventAlbumUpdated, updated[i])
	}
}

// groupByFolder buckets a walk's files by their album name, preserving the order
// the source reported so the run's events stay stable between syncs. Two folders
// sharing a name still merge into one album; the first known folder id wins (a
// file merged up from a subfolder carries none).
func groupByFolder(entries []repo.MediaEntry) []*albumGroup {
	groups := make([]*albumGroup, 0, len(entries))
	index := make(map[string]*albumGroup, len(entries))
	for _, entry := range entries {
		g := index[entry.ParentFolderName]
		if g == nil {
			g = &albumGroup{name: entry.ParentFolderName, folderID: entry.ParentFolderID, path: entry.ParentPath}
			index[entry.ParentFolderName] = g
			groups = append(groups, g)
		}
		if g.folderID == 0 {
			g.folderID = entry.ParentFolderID
		}
		g.entries = append(g.entries, entry)
	}
	return groups
}

// syncGroup reconciles one walked folder with its album: it resolves the
// album (following a rename), upserts every file, retires the rows of the
// files that are gone unless a replacement takes them over, then brings the
// cover and the sidecar files up to date.
func (uc *UseCase) syncGroup(ctx context.Context, group *albumGroup, sidecars []repo.MediaEntry) (*albumSyncStats, error) {
	album, res, err := uc.albums.ResolveByFolder(ctx, repo.DiscoveredFolder{
		ID:   group.folderID,
		Name: group.name,
		Path: group.path,
	}, uc.defaultMode)
	if err != nil {
		return nil, fmt.Errorf("SyncUseCase - SyncImages - ResolveByFolder %q: %w", group.name, err)
	}
	// A rename has already moved the row to the folder's name, so from here
	// on the album is only known by the name the walk reported.
	st := &albumSyncStats{
		albumID:     album.ID,
		albumPath:   album.SourcePath,
		created:     res.Created,
		renamedFrom: res.RenamedFrom,
	}

	fileIDs := make([]int64, 0, len(group.entries))
	var fresh []repo.MediaEntry
	for i := range group.entries {
		entry := &group.entries[i]
		fileIDs = append(fileIDs, entry.FileID)

		// A revived soft-deleted row is an update, not new content.
		inserted, uerr := uc.images.UpsertByFileID(ctx, uc.image(album.ID, entry))
		if uerr != nil {
			return nil, fmt.Errorf("SyncUseCase - SyncImages - UpsertByFileID fileID=%d: %w", entry.FileID, uerr)
		}
		if inserted {
			fresh = append(fresh, *entry)
		}
	}

	removed, err := uc.images.SoftDeleteByAlbumNotInFileIDs(ctx, album.ID, uc.sourceName, fileIDs)
	if err != nil {
		return nil, fmt.Errorf("SyncUseCase - SyncImages - SoftDeleteByAlbumNotInFileIDs album %q: %w", group.name, err)
	}

	// Before the cover is chosen: a replacement drops the row it was inserted as.
	if fresh, removed, err = uc.adoptReplacements(ctx, album.ID, fresh, removed, st); err != nil {
		return nil, err
	}
	uc.countAdded(st, album.ID, group.name, fresh)
	st.countRemoved(removed)

	// Detect cover: look for an image whose filename matches cover.* or _cover.*
	// Cover detection is best-effort; errors do not abort the sync.
	if cerr := uc.updateCover(ctx, album.ID); cerr != nil {
		// Non-fatal: log via error return but continue processing other albums.
		_ = cerr // caller (scheduler) logs the returned error; we just skip this album's cover
	}

	if st.filesChanged, err = uc.syncSidecars(ctx, &album, sidecars); err != nil {
		return nil, err
	}
	return st, nil
}

// image is the row a walked file is stored as in albumID.
func (uc *UseCase) image(albumID int, entry *repo.MediaEntry) entity.Image {
	return entity.Image{
		FileID:    entry.FileID,
		URL:       entry.Name, // store filename; full link resolved at send time via the MediaSource
		Source:    uc.sourceName,
		AlbumID:   albumID,
		Kind:      entry.Kind,
		SizeBytes: entry.Size,
	}
}

// countAdded records the files a run discovered: the ones the upsert
// inserted that took no gone file's place.
func (uc *UseCase) countAdded(st *albumSyncStats, albumID int, albumName string, fresh []repo.MediaEntry) {
	for i := range fresh {
		entry := &fresh[i]
		if entry.Kind == entity.MediaKindVideo {
			st.newVideos++
		} else {
			st.newImages++
		}
		if len(st.fileNames) < maxEventFileNames {
			st.fileNames = append(st.fileNames, entry.Name)
		}
		if len(st.newMedia) < maxEventMedia {
			img := uc.image(albumID, entry)
			img.AlbumName = albumName // no DB round-trip yet, so carry it from the walk
			st.newMedia = append(st.newMedia, img)
		}
	}
}

// countRemoved folds a soft-delete result into the album's counters.
func (st *albumSyncStats) countRemoved(removed []entity.Image) {
	for i := range removed {
		img := &removed[i]
		if img.Kind == entity.MediaKindVideo {
			st.removedVideos++
		} else {
			st.removedImages++
		}
		if len(st.removedNames) < maxEventFileNames {
			st.removedNames = append(st.removedNames, img.URL)
		}
	}
}

// recordEvents persists this run's events in album name order, so the output is
// deterministic. Each saved event is filed by whether its type maps to a
// delivery-rule trigger: those go to report.Events and may reach Discord, the
// rest to report.Notices, which the activity log reads and the notifier never
// touches.
func (uc *UseCase) recordEvents(ctx context.Context, report *entity.SyncReport, stats map[string]*albumSyncStats) error {
	names := make([]string, 0, len(stats))
	for name := range stats {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		st := stats[name]
		pending := pendingEvents(name, st)
		for i := range pending {
			saved, err := uc.events.Insert(ctx, pending[i])
			if err != nil {
				return fmt.Errorf("SyncUseCase - SyncImages - events.Insert %s %q: %w", pending[i].EventType, name, err)
			}
			if entity.SyncEventTriggerType(saved.EventType) == "" {
				report.Notices = append(report.Notices, saved)
				continue
			}
			// Attach the in-memory media after persistence (it is never stored).
			saved.NewMedia = st.newMedia
			report.Events = append(report.Events, saved)
		}
	}

	return nil
}

// pendingEvents turns one album's counters into the events they call for, in a
// stable order: the rename first, then what the run added, then what it
// replaced, then what it took away. An album can produce all four — a renamed
// folder may have gained files, had some converted and lost others in the
// same run.
func pendingEvents(name string, st *albumSyncStats) []entity.SyncEvent {
	var events []entity.SyncEvent

	if st.renamedFrom != "" {
		events = append(events, entity.SyncEvent{
			EventType:    entity.SyncEventAlbumRenamed,
			AlbumID:      st.albumID,
			AlbumName:    name,
			PreviousName: st.renamedFrom,
		})
	}

	if st.created || st.newImages > 0 || st.newVideos > 0 {
		eventType := entity.SyncEventFilesAdded
		if st.created {
			eventType = entity.SyncEventAlbumCreated
		}
		events = append(events, entity.SyncEvent{
			EventType: eventType,
			AlbumID:   st.albumID,
			AlbumName: name,
			AlbumPath: st.albumPath,
			NewImages: st.newImages,
			NewVideos: st.newVideos,
			FileNames: st.fileNames,
		})
	}

	if st.replacedImages > 0 || st.replacedVideos > 0 {
		events = append(events, entity.SyncEvent{
			EventType: entity.SyncEventFilesReplaced,
			AlbumID:   st.albumID,
			AlbumName: name,
			NewImages: st.replacedImages,
			NewVideos: st.replacedVideos,
			FileNames: st.replacedNames,
		})
	}

	// A vanished album is worth an event even when it held no files; a folder
	// that survived only reports what it actually lost.
	if st.vanished || st.removedImages > 0 || st.removedVideos > 0 {
		eventType := entity.SyncEventFilesRemoved
		if st.vanished {
			eventType = entity.SyncEventAlbumMissing
		}
		events = append(events, entity.SyncEvent{
			EventType:     eventType,
			AlbumID:       st.albumID,
			AlbumName:     name,
			RemovedImages: st.removedImages,
			RemovedVideos: st.removedVideos,
			FileNames:     st.removedNames,
		})
	}

	return events
}

// updateCover queries the DB for a cover image in the album and updates the album record.
func (uc *UseCase) updateCover(ctx context.Context, albumID int) error {
	cover, found, err := uc.images.FindCoverByAlbum(ctx, albumID)
	if err != nil {
		return fmt.Errorf("SyncUseCase - updateCover - FindCoverByAlbum albumID=%d: %w", albumID, err)
	}

	if found {
		if err = uc.albums.SetCover(ctx, albumID, cover.ID); err != nil {
			return fmt.Errorf("SyncUseCase - updateCover - SetCover albumID=%d: %w", albumID, err)
		}
	} else {
		if err = uc.albums.ClearCover(ctx, albumID); err != nil {
			return fmt.Errorf("SyncUseCase - updateCover - ClearCover albumID=%d: %w", albumID, err)
		}
	}
	return nil
}
