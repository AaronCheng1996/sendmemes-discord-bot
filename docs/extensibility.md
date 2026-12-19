# Extending sendmemes

What can be changed or added without forking the bot, and where each piece is
described. Most extension points are outside the process: something you run
next to the bot talks to it over HTTP, with a key that opens only what it
needs. The rest are tables in the code, so a new entry is one place to edit.

## Without touching the code

| To | Use | Described in |
|---|---|---|
| Show some albums in a view of their own | A sendmemes-web plugin that registers a renderer, plus the album's `display` set to it | [web/docs/plugins.md](../web/docs/plugins.md), the Albums page |
| Give a plugin per-album settings | The album's `attributes` (one top-level key per plugin), editable as a form when `album_attributes_schema` is set | README, [Admin REST API](../README.md#admin-rest-api-v1admin-gated-by-x-admin-key) |
| Keep an album's settings in the library itself | An `album.json` beside its files; other files matching `sidecar_files` travel with the album and reach plugins | README, [Sidecar files](../README.md#sidecar-files-and-albumjson) |
| Make one album from many folders | `album_merge_paths` | README, [Reorganizing the media library](../README.md#reorganizing-the-media-library) |
| Attach results of your own to every file (tags, ratings, characters) | An annotation worker with an `annotations:work` key | README, [Annotation workers](../README.md#annotation-workers) |
| Read the words in pictures | The OCR sidecar, or a reader of your own with an `image-text:work` key | README, [Text in pictures](../README.md#text-in-pictures-ocr) |
| Hear what happens (new albums, syncs, runs, alerts, ratings) | A webhook, or the event feed with an `events:read` key | README, [Events and webhooks](../README.md#events-and-webhooks) |
| Report a job of your own to the run log and its alerts | `POST /v1/runs` with a `runs:write` key | README, [Logs](../README.md#logs-and-reporting-runs-from-outside) |
| Add a Discord command another service answers | Settings → Custom commands | README, [Custom commands](../README.md#custom-commands) |
| Put a page of your own tool into the dashboard | `EXT_PAGES`; the bot serves it at `/v1/ext/<name>/` behind the admin sign-in | README, [Pages of other services](../README.md#pages-of-other-services-in-the-dashboard) |
| Put your own words into captions | `{attr.KEY}` placeholders, read from album attributes | README, [Placeholders](../README.md#placeholders) |
| Serve the library from somewhere other than pCloud or a folder | `MEDIA_SOURCE=http` and a JSON index | README, [Media sources](../README.md#media-sources) |

Keys are made in Settings → API keys, each with only the scopes it needs, and
can be revoked one at a time. The viewer key (`VIEWER_API_KEY`) is separate and
read-only.

A typical private format combines several of these: the album's folder holds
an `album.json` that sets its `display` to your renderer and its
`attributes` to the renderer's settings, a plugin in sendmemes-web draws it,
and, if the format needs data the bot cannot derive, a worker writes it as
annotations. None of that lives in this repository.

## In the code

Each of these is a list a new entry is added to. A test fails when an entry
is missing somewhere it must also appear.

| What | Where | Kept in step by |
|---|---|---|
| A media source kind | `internal/repo/mediasource` (`kinds`), plus its name in `entity.ManagedMediaSources` | `TestKindsAreManaged` |
| A send mode | `entity.SendModes`, and its deliverer in `internal/controller/discord/deliver.go` | `TestEverySendModeHasADeliverer` |
| A delivery trigger | `entity.Triggers` | `TestEveryTriggerNamesAKnownCaptionContext` |
| A caption placeholder | `entity.captionTokens`, and the token builder of its context | `TestCaptionTokensMatchTheTable` |
| A built-in Discord command | `commands()` in `internal/controller/discord/commands.go`; both the slash and the `!` form come from it | `TestCommandTable` |
| An event type | `entity.EventTypes` (set `Viewer` when it changes what sendmemes-web shows) | |
| An API scope | `entity.APIScopes` | |
| A runtime option | a field of `entity.AppOptions`; no migration needed | |

The dashboard reads the lists it offers (send modes, triggers, placeholders,
event types, scopes, built-in displays) from `GET /v1/admin/meta`, so a new
entry shows up there without a UI change. Renderers that plugins add are
named to it in the `viewer_displays` option instead.
