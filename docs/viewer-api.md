# Viewer API

The read-only API behind [sendmemes-web](https://github.com/AaronCheng1996/sendmemes-web)
(the `web/` submodule). The site caches files and looks after its own accounts;
the bot stays the only thing that holds pCloud credentials.

```
browser --HTTPS--> sendmemes-web --X-Viewer-Key--> sendmemes-discord-bot --> pCloud
                   accounts, cache                 /v1/viewer/*
```

The bot does not need to be reachable from the internet for this, only from
sendmemes-web.

## Where things are

- `entity/viewer.go`: `MediaVariant` (`thumb` | `original`), `ViewerAlbum`,
  `ViewerAlbumQuery`, and `ErrViewerNotFound`. The same error covers "never
  existed", "soft-deleted" and "album missing", so a probe cannot tell them apart.
- `repo.MediaSource.OpenMedia`: the pCloud client resolves `getfilelink`
  (originals) or `getthumblink` (512px stills), caches both for 50 minutes, and
  streams the bytes on a client with no overall timeout, forwarding `Range`. The
  local source opens the file and honors single byte ranges itself.
- `usecase/viewer`: list, get, random, feed and like, plus `Signer`. Sidecar
  files are served from their kept text (`AlbumFile`) or streamed from the
  media source as the sync reads them (`OpenAlbumFile`), ranges included.
- `controller/restapi/v1/viewer.go`: the routes. Responses are their own DTOs
  (`response/viewer.go`).

## Security model

- **Three keys, three blast radii.** Admin rewrites everything. Ingest appends
  run records. Viewer reads the library and likes albums. Only the viewer key
  is given to the public-facing site.
- **Media URLs sign themselves**: `exp` plus an HMAC over `id:variant:exp`, keyed
  from `VIEWER_API_KEY`. Expiry is bucketed to 12-hour windows (valid 12-24 h).
- **`nsfw` is reported, not enforced.** Anyone holding the viewer key can read
  every album; sendmemes-web decides which of its users see which. An album
  whose send config cannot be parsed is reported as NSFW.

## How an album is shown

Every album card carries `display`, already resolved: the album's own setting
when it has one, else its send mode's default (`Order` → `reader`, the rest →
`grid`). A value other than `grid` or `reader` names a renderer a viewer plugin
registers; a viewer without that renderer falls back to the mode's default, so
`mode` is still sent. `attributes` carries the album's free-form settings for
those renderers (left out when empty). Both are set on the dashboard's album
editor or through the admin API.

## Limitations

- Local media source: `OpenMedia` rebuilds the path as `album/file`, so a file
  nested below its album folder is not found. `ResolveDownloadURL` has the same
  bug for the `/media/*` route.
- Album cards look up a cover per album without one (N+1 queries per page).
- Local-source "thumbnails" are the originals; nothing is resized.
