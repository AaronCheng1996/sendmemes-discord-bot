# sendmemes-discord-bot

[![Go Version](https://img.shields.io/github/go-mod/go-version/AaronCheng1996/sendmemes-discord-bot)](go.mod)
[![CI](https://github.com/AaronCheng1996/sendmemes-discord-bot/actions/workflows/ci.yml/badge.svg)](https://github.com/AaronCheng1996/sendmemes-discord-bot/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/github/license/AaronCheng1996/sendmemes-discord-bot)](LICENSE)

A self-hostable Discord bot that periodically posts albums of memes to a
channel, complete with a Vue admin dashboard for managing albums, delivery
rules, and sync status.

## Highlights

- **No cloud account required** — point it at a local folder
  (`MEDIA_SOURCE=local`) or a pCloud account; either way, `docker compose up`
  gets you a running bot + dashboard.
- **Configurable delivery** — per-album send modes (random batch, ordered
  comic, single image, video, or a fully custom batch shape), scheduled or
  event-triggered delivery rules, layered message styling, rich Discord
  embeds.
- **Admin dashboard** — an Overview page with live system status, plus
  CRUD screens for albums, images, delivery rules, and a sync activity feed.
- **A site for looking at it all** — a phone-first feed of daily picks and an
  album browser, with accounts for your friends
  ([sendmemes-web](https://github.com/AaronCheng1996/sendmemes-web)).
- **Search memes by what they say** — a sidecar reads the text in every
  picture on your own machine, and the site finds pictures by it
  ([Text in pictures](#text-in-pictures-ocr)).
- **Engagement built in** — reaction-based album ratings, an auto 👍 on every
  post, and a `/album_stats` leaderboard.

## Screenshots

**Overview dashboard**

![Overview dashboard](docs/img/overview.png)

**Albums**

![Albums list](docs/img/albums.png)

**Delivery rules**

![Delivery rules](docs/img/rules.png)

**Discord post**

![Discord embed post](docs/img/discord-post.png)

## Quickstart

1. Create a Discord application + bot at the
   [Discord Developer Portal](https://discord.com/developers/applications),
   invite it to your server (`bot` + `applications.commands` scopes; grant
   Send Messages, Attach Files, Add Reactions, and Create Public Threads),
   and copy its token.
2. `cp .env.example .env` and fill in three variables: `DISCORD_TOKEN`,
   `ADMIN_API_KEY` (any string — gates the admin API and dashboard sign-in),
   and `MEDIA_SOURCE=local` (no cloud account needed — drop meme folders into
   `./media/<album name>/<file>` and uncomment the `./media:/media` volume
   under the `app` service in `docker-compose.yml`).
3. `git submodule update --init --recursive && docker compose up -d --build`
4. Open `http://localhost:8081` and sign in with `ADMIN_API_KEY`.

See [Running locally](#running-locally) below for the pCloud-backed path and
other options.

## Features

### Discord side

- **Delivery rules** — a configurable list (`delivery_rules`) drives all
  Discord posting. Each rule has a `trigger_type`:
  - `scheduled` — every `send_interval`, deliver a random album to the rule's
    channel (anti-repeat via `history_size` + `last_sent_at`; the exclusion
    window resets once every album has cycled through). The rule's `selection`
    sets the odds: `uniform` (the default) gives every eligible album the same
    chance; `rating` weights each by its reactions, **weight = 1 +
    max(`positive_rating`, 0)** — an album with 4 reactions is five times as
    likely as one with none, and an unrated album still comes up now and then.
    Selection only changes the odds: the history window, the album filter and
    the missing-album exclusion still decide which albums are in the running,
    and the window still resets the same way. The rule's `send_mode` can fix
    the format of everything it posts (`Random`, `Order`, `Single`, `Video` or
    `Custom`) whatever each album is set to; empty, the default, lets every
    album post in its own mode. The album's own `send_config_json` (batch size,
    caption, NSFW) still applies on top. A rule set to `Video` draws only from
    albums that hold a video, so a send never lands on an album with nothing to
    post, and its preview counts only those albums.
  - `new_album` / `new_files` — when a sync discovers a new album, or new
    files in an existing album, post the new media to the rule's channel.
  - `digest` — every `send_interval`, post a recap of what the library gained
    since the previous digest instead of an album (see [Digest rules](#digest-rules)).
  - `catalog` — keep one post per album in a forum channel: a new album opens
    one, its new files go into it (see [Album catalogs](#album-catalogs)).

  Rules are managed from the admin UI or the `/schedule` slash/prefix command
  (`list` / `add` / `remove`). A goroutine per `scheduled` and `digest` rule is
  reconciled from the DB every ~30s; any edit to a rule (interval, channel,
  styling, album scope) restarts its goroutine within that window. Env
  (`DISCORD_CHANNEL_ID`, `DISCORD_NOTIFY_CHANNEL_ID`) seeds default rules once
  when the table is empty.
- **Typed delivery** — each album's `send_mode` controls the message format:
  `Random` (size-fitted batch of images), `Order` (comic pages in natural
  filename order; first batch only — the 📖 button posts the rest in a thread),
  `Single` (one image),
  `Video` (one random video — uploaded as an attachment when it fits the
  upload budget, otherwise posted as a permanent pCloud public link),
  `Custom` (batch built from the album's `send_config_json`: `batch_size`,
  `include_cover`, `ordered`, `caption`, `nsfw` — see the Config button on the
  Albums page). `caption` and `nsfw` (spoiler-tagged attachments) apply to
  every mode, not just `Custom`. Set the mode from the admin UI (one album at
  a time, or several at once by ticking them on the Albums page) or the
  `album_mode` command. A scheduled rule may override it for its own
  posts (see `send_mode` above).
- **Commands** — every command works both as a slash command and as a `!`
  message: `/album name:Cats` and `!album Cats` run the same code. A `!`
  message takes the options in order, one word each, except that the last
  text option takes the rest of the line (album names have spaces), so it is
  `!album_mode <mode> <name>` and `!schedule add <trigger> <channel>
  [interval] [history_size] [name]`. Commands that change configuration
  (`album_mode`, `schedule add`/`remove`) need Manage Channels on either
  front end. `!ping` has no slash form. The dashboard can add commands of its
  own, answered by an outside service (see [Custom commands](#custom-commands)).
- **Videos outside Video mode** — an album may hold clips as well as stills, and
  every mode except `Video` treats them as ordinary attachments: Discord renders
  an uploaded video with its own inline player, so a short clip behaves like a
  GIF. They go through the same size budget as everything else, so an oversized
  clip is dropped from a scheduled batch or named in a full album's skipped-files
  notice — set the album to `Video` mode when its files are large enough to want
  the public-link fallback instead. Album covers and dashboard thumbnails stay
  image-only, since a video has no still to show.
- **Upload budget** — Discord's attachment cap has moved more than once (25 MB,
  then 10 MB in Sept 2024, then 20 MB in Aug 2026) and a server's Boost level
  raises it further for everyone posting there. `DISCORD_UPLOAD_LIMIT_MB`
  (default 20) sets the floor; the bot reads the target server's Boost tier and
  uses the higher of the two. Guessing high is the costly direction — Discord
  rejects an over-budget message whole. Getting it wrong is survivable: a
  rejection sheds half the attachments and retries, down to a single file, so a
  post still lands while you correct the setting. When a send fails for good, the
  bot says so in the channel instead of only the log — naming the album, and the
  file when it is down to one — at most one notice per channel per 30s.
- **Full album posts** — the 📖 button under a scheduled or test album post
  (every mode except `Video`, whose posts carry no button), or `/full_album`,
  opens a thread and posts every image in the album, 10 per message, in order.
  Files too large for a single Discord message are the only ones skipped, and
  the thread says which ones they were. Albums larger than
  `FULL_ALBUM_PAGE_THRESHOLD` (default 200) stop after `FULL_ALBUM_PAGE_SIZE`
  images (default 100) and close with a button that posts the next page, so a
  thousand-image album does not arrive all at once.
- **Rich sync notifications** — `new_album` / `new_files` rules post the actual
  discovered media, merged into one size-fitted message (up to 10 files). Clips
  ride along with the stills whenever their recorded size fits the upload budget;
  only a video too large to upload falls back to a permanent pCloud public link.
  The first-ever import is suppressed to avoid flooding, and every discovery is
  also stored for the Activity page.
- **Reaction feedback** — a reaction other than the bot's own on a scheduled
  message increments the album's `positive_rating`. Which album each scheduled
  post shows is stored (`rated_messages`), so reactions keep counting after a
  restart. By default any reaction counts; the `rating_emojis` option narrows it
  to a list (a unicode emoji, a custom emoji's name, or its `name:id`). The bot
  auto-adds a 👍 to its own posts so the mechanic is discoverable;
  `/album_stats` lists the top 10 albums by rating.
- **Media sync** — periodically walks the configured media source (pCloud or
  a local directory, see below) and reconciles albums, images, and videos
  (file sizes included). The cadence is runtime-configurable
  (`app_settings.sync_interval`, seeded from `PCLOUD_SYNC_INTERVAL`) and can
  be triggered on demand. pCloud download URLs are short-lived, so the bot
  resolves them on demand and caches them in memory (~50 min TTL) to keep
  pCloud API usage low; local files have no such expiry.

### Reorganizing the media library

A sync never deletes a row. Everything it can no longer find is *retired* with a
flag, so nothing is lost if a folder was only moved away for a while.

**A folder that disappears** is flagged with `missing_since`, and its files with
`deleted_at`. Both are hidden from the dashboard by default (tick **Show
missing** on the Albums page, **Show deleted** on Images) and the Activity page
records a **Folder removed** event naming what went with it:

- The album keeps its `positive_rating`, send mode and config.
- Missing albums are skipped by scheduled delivery, so the channel stops
  receiving failed sends for files that no longer exist.
- If the folder comes back, the next sync clears both flags automatically. The
  revived files are *not* announced as new content — they were never new.
- To remove it for good, delete the album from the Albums page; its image rows
  are cascaded away with it.

**Files removed from a folder that survived** are retired the same way and
recorded as a **Files removed** event. Removals are only ever written to the
activity log; they are never posted to Discord.

**A file replaced by one of the same name keeps its row.** Converting
`dance.gif` to `dance.webp` (or deleting a file and uploading it again) gives
it a new file id, which on its own would read as one file removed and one
discovered, and post the "new" one to Discord. Instead, when a sync finds a
new file whose name, up to the extension and ignoring case, matches exactly
one file the same folder no longer holds, the old row takes the new file
over: its id stays, and so does everything keyed on it (text read off the
picture, annotations, likes on the viewer). Its kind follows the new file, so
a GIF replaced by an MP4 becomes a video. The Activity page records a **Files
replaced** event and nothing reaches Discord. When two new files share the
name (`dance.webp` and `dance.mp4` for one `dance.gif`), nothing is paired and
the change is reported as before.

**A renamed folder keeps its album.** Every album records the source's own
`folder_id` (a pCloud `folderid`, which survives a rename), so a sync resolves a
walked folder like this:

| What the walk finds | What happens |
|---|---|
| An album with that name | It is the album; its `folder_id` is (re)bound to the walked folder |
| No such name, but an album with that `folder_id` | Same folder under a new name: the album is **renamed in place**, keeping its rating, send mode and config, and a **Renamed** event is logged |
| Neither | A new album is created |

The name is checked first, so it stays the album's identity: if a rename would
collide with an album that already owns the new name, that album wins and the
folder id moves to it. Local-filesystem sources have no stable folder id (a
directory is only its path), so renaming a local folder still reads as a new
album.

As a safety net, a sync that finds **no media at all** skips the missing pass
entirely and logs a warning — that almost always means a broken source, a wrong
root ID or expired credentials rather than an intentionally emptied library.

**One album from many folders.** An album is normally one folder. A comic kept
as a folder per chapter would then be a dozen albums; list its folder in the
`album_merge_paths` option (Settings → Sync, or `PATCH /v1/admin/options`) and
every folder below it belongs to its album instead. Paths are spelled the way
rule filters spell them (`Media/Comics/Series`, whole segments, case ignored).
A merged file is named after its subfolders, `Vol1 - Ch1 - 001.jpg`, so the
album reads chapter by chapter. The chapters' own albums stop being seen, so
they are flagged missing like any vanished folder, and their files move over
without being announced again. When two merge paths nest, the outer one wins.

### Sidecar files and `album.json`

Besides pictures and videos, a sync keeps the files the `sidecar_files` option
names: shell globs on the file name, case ignored, `["album.json"]` when unset
(an empty list keeps none). Each is listed with its album; its text is stored
too when it is UTF-8 and at most 64 KiB. A file is read again only when the
source reports it changed (pCloud's content hash, a local file's size and
modification time). A file in a merged subfolder keeps its prefix, so only an
`album.json` directly in the album's folder is the album's.

`album.json` is also applied to its album whenever it changes:

```json
{
  "display": "spread",
  "attributes": { "spread": { "rtl": true } },
  "anything": "else is left for plugins to read"
}
```

`display` sets the album's viewer display, and `attributes` is merged over the
album's own (a key set to `null` removes it), exactly as a batch edit does. A
file that cannot be applied changes nothing and says why in the album's file
list. Since the file wins whenever it changes, an album's dashboard edits last
only until its `album.json` is edited next.

The viewer API lists an album's files and serves each one: its kept text
(`GET /v1/viewer/albums/:id/files/:name`), or its bytes as stored, streamed
from the media source with `Range` honored (`…/files/:name/raw`), which is how
a file too large or not text enough to be kept is still read, one range at a
time if need be. That is how a viewer site's plugins read them; the dashboard
shows them in the album's settings. A change to an album's files publishes
`album.updated`.

### Scoping a rule to part of the library

Every album records the full path of its source folder (`albums.source_path`,
the walked root's own name included, e.g. `Media/Crawler/SomeArtist`), and a
delivery rule can narrow itself to a subtree of that:

| Albums | Behaviour |
|---|---|
| **All albums** | The default — the rule covers the whole library |
| **Only these paths** | The rule applies to those folders and everything under them |
| **All except these paths** | The rule applies to everything else |

A path matches the folder itself and everything beneath it, case-insensitively
and on whole segments, so `Media/Crawler` covers `Media/Crawler/SomeArtist` but
never `Media/CrawlerOld`.

The point is that a subtree keeps growing without anyone touching the rule
again. A crawler dropping artwork into `Media/Crawler/<Artist>` mints a new
album per artist; one scheduled rule set to **All except `Media/Crawler`** keeps
every one of them out of the daily push, and one `new_files` rule set to **Only
`Media/Crawler`** posts them to a channel of their own as they arrive.

Scoping applies to how a rule *picks* an album: the scheduled draw, the manual
"send now" for that rule's channel, and the rule's own preview. Naming an album
explicitly — `/album <name>`, the Full-album button, an album's Send test —
still reaches anything, and Discord's own random-album commands still draw from
the whole library.

An album that has not been synced since `source_path` was added has no path
recorded. Such an album stays *inside* an exclude filter and *outside* an
include one, so an unsynced library keeps behaving as it did rather than
silently dropping out of the daily push.

**Setting it up in the dashboard.** On the **Schedule** page, the rule table has
an **Albums** column showing each rule's scope (`All albums`, `Only …`,
`Except …`). Press **Edit** on a rule, or **New rule** for a fresh one, and that
column becomes a mode select; choosing anything but *All albums* reveals a paths
box that takes **one path per line** (surrounding slashes are trimmed on save).
Edits reach the running scheduler within ~30s.

To keep a crawler's output out of the daily push while still announcing it, two
rules do the job:

| Rule | Trigger | Albums |
|---|---|---|
| Daily push | `scheduled` | All except these paths → `Media/Crawler` |
| Crawler finds | `new_files` | Only these paths → `Media/Crawler` |

The dashboard does not yet display `source_path`, so the exact string to type —
whether the walked root contributes a leading segment — is easiest to read off
the API after the first sync:

```bash
curl -s -H "X-Admin-Key: $ADMIN_API_KEY" "$API/v1/admin/albums?limit=200" \
  | jq -r '.items[] | "\(.name)\t\(.source_path)"'
```

### Logs, and reporting runs from outside

Every scheduled send and every sync writes one row to `task_runs`, and the
dashboard's **Logs** page shows one line per run — collapsed by default,
expanded on click to reveal the run's `detail` payload and any error. That is
the point of the table: "how did the 2pm push go" is one row, not ten log lines.
Rows older than **30 days** are swept automatically.

External clients report their own runs to a **write-only** endpoint guarded by
`INGEST_API_KEY`, a credential deliberately separate from `ADMIN_API_KEY` — a
crawler running on another host should be able to append run records, not
rewrite delivery rules. Report a finished run in one call:

```bash
curl -X POST "$API/v1/runs" \
  -H "X-Ingest-Key: $INGEST_API_KEY" \
  -H 'Content-Type: application/json' \
  -d '{
    "source": "crawler",
    "task": "SomeArtist",
    "status": "succeeded",
    "summary": "Fetched 14 new images, 0 skipped",
    "detail": {"downloaded": 14, "skipped": 0}
  }'
```

`status` is `succeeded`, `failed` or `running`. A terminal status completes the
run in that one call; `running` returns an id to close later, which is worth it
only for work long enough to be worth watching:

```bash
curl -X PATCH "$API/v1/runs/123" \
  -H "X-Ingest-Key: $INGEST_API_KEY" \
  -H 'Content-Type: application/json' \
  -d '{"status": "failed", "summary": "Gallery returned 403", "error": "HTTP 403"}'
```

| Field | POST | PATCH | Notes |
|---|---|---|---|
| `source` | required | — | Groups rows and fills the page's filter. Free-form; the client names itself |
| `task` | optional | — | What the run was about: an artist, a rule, a channel |
| `status` | required | required | `running` / `succeeded` / `failed`, case-insensitive |
| `started_at` | optional | — | RFC 3339. Defaults to now, so a client may backdate a run it reports late |
| `finished_at` | optional | optional | Filled in automatically for a terminal status; forced to null for `running` |
| `summary` | optional | optional | The one line the collapsed row shows |
| `detail` | optional | optional | Any JSON object — the expandable payload |
| `error` | optional | optional | Shown above the detail when the row is expanded |

Limits, so a misbehaving client cannot fill the table a field at a time:
`source` and `task` are truncated at 200 characters, `summary` at 2000 and
`error` at 4000. `detail` is **rejected** past 16 KB of JSON rather than
truncated — half an object helps nobody, and a client that outgrew the cap
should hear about it.

Failures come back as `400` with `{"error": "..."}`; a missing or wrong
`X-Ingest-Key` is `403`/`401` with a plain-text body. `Authorization: Bearer …`
works in place of the header.

The key lives in `app_settings` and is set from **Settings → Logs**, which takes
a replacement but never shows the stored one — an admin can rotate the
credential, not read it back. `INGEST_API_KEY` seeds it on first boot and
remains the fallback while nothing is stored, so an existing deployment keeps
working and a cleared field does not lock a client out.

#### Per-client API keys

The single ingest key opens both the run log and the OCR queue, and every
client that holds it holds the same secret. **Settings → API keys** makes one
key per client instead, each limited to the scopes it calls:

| Scope | Opens |
|---|---|
| `runs:write` | `POST /v1/runs`, `PATCH /v1/runs/:id` |
| `image-text:work` | `/v1/image-text/*`, the OCR worker's queue |
| `events:read` | `GET /v1/events`, the [event feed](#events-and-webhooks) |
| `annotations:work` | `/v1/annotations/*`, an [annotation worker](#annotation-workers)'s queue |

A key is shown once, when it is made (it starts `smk_`); only a hash is stored,
and the list shows a prefix, the scopes and when it was last used. Revoking one
takes effect at once. Send it as `X-API-Key`, `X-Ingest-Key` or
`Authorization: Bearer …`. A known key without the route's scope gets `403`, an
unknown or revoked one `401`. The single ingest key keeps working beside them
for everything it always opened, so moving clients over can happen one at a
time. The same is available through the admin API: `GET /api-keys`,
`POST /api-keys` (`{"name", "scopes": [...]}`, answered with the secret) and
`DELETE /api-keys/:id`.

This is not the same thing as the in-memory job list behind the dashboard's
progress indicator: that one is capped at 50 and forgotten on restart, and it
exists to show what is running right now. `task_runs` is the durable history.

### Operator alerts

The bot reports its own failures to a Discord channel, so a broken sync is
noticed by someone who can fix it rather than sitting in a log. It alerts on:

- any `task_runs` row that ends `failed` — its own syncs, scheduled sends and
  digests, and whatever reports through `/v1/runs` (the crawler, the backup
  and OCR sidecars);
- a sync whose scan returned no media at all (`sync` / `empty scan`), which
  succeeds as far as the run log is concerned but almost always means broken
  credentials or a wrong root folder;
- the media source rejecting the bot's credentials (`pcloud` / `auth`), from a
  sync or from resolving a download link during a send. The run that hit it
  fails too, so expect both alerts.

Each (source, task) pair alerts at most once per 6 hours; repeats in between
are counted and mentioned by the next alert. When a pair that alerted next
succeeds, a ✅ recovery notice follows. That state is in memory, so a restart
forgets open incidents (at worst one alert repeats).

The channel is `DISCORD_ALERT_CHANNEL_ID`, overridden by the one set on the
Settings page. Alerts are on by default whenever a channel is known.

| Endpoint | |
|---|---|
| `GET /v1/admin/alert-settings` | `{"enabled": true, "channel_id": "…", "source": "settings"\|"env"\|"none", "env_channel_id": "…", "effective_channel_id": "…"}` — `channel_id` is the stored value, `effective_channel_id` the one in force |
| `PUT /v1/admin/alert-settings` | `{"enabled": true, "channel_id": "123"}`; a field left out keeps its value, `"channel_id": ""` falls back to the env var. Audited as `settings.alerts` |
| `POST /v1/admin/alert-settings/test` | Posts a test alert even while alerts are off: `{"sent": true, "channel_id": "…"}`, or 400 with the reason |

Every alert, and every recovery, is also published as an event
(`alert.raised`, `alert.recovered`), whether or not the Discord channel is on.
A webhook subscribed to them carries alerts anywhere else: a phone push
service, another chat app. See the next section.

### Events and webhooks

The bot keeps an outbox of what happened, for clients outside it: a webhook it
posts to, or a feed a client polls. Every event has an id that only grows, a
type, a time and a JSON `data` object. Events are kept for 30 days.

| Type | When | `data` |
|---|---|---|
| `album.created` | A sync found a new album, or one was created on the dashboard | `album_id`, `album_name`, and from a sync the counts and sample `file_names` |
| `album.files_added` | A sync found new files in an album | as above, with `new_images`, `new_videos` |
| `album.files_removed` | A sync no longer finds some of an album's files | `removed_images`, `removed_videos` |
| `album.renamed` | A sync followed a folder to a new name | `previous_name` |
| `album.missing` | A sync no longer finds an album's folder | |
| `album.updated` | An album's settings changed on the dashboard (one event per album of a batch), or a sync changed its sidecar files | `album_id`, `album_name`; `file_names` when sidecar files changed |
| `album.deleted` | An album was deleted on the dashboard | `album_id`, `album_name` |
| `album.rated` | A reaction that counts as a rating in Discord, or a like on the viewer | `album_id`, `album_name`, `via` (`discord` or `viewer`) |
| `sync.finished` | A sync changed something (a sync that changed nothing publishes nothing) | `initial_import`, `albums_created`, `albums_changed`, `missing_albums`, `empty_scan` |
| `run.finished` | Any task run finished: a send, a sync, an external client's run | `run_id`, `source`, `task`, `status`, `summary`, `error`, `started_at`, `finished_at` |
| `delivery.sent` | A scheduled post or a digest reached Discord (right after its `run.finished`) | `run_id`, `source`, `task`, `summary`, `rule_id`, `channel_id`, `message_id`, and for a post `album_id`, `album_name`, `send_mode` |
| `alert.raised`, `alert.recovered` | An operator alert went out | `source`, `task`, `summary`, `error`, `at`, `since`, `failures`, `suppressed`, `run_id` |
| `webhook.ping` | The dashboard's **Test** button | `webhook_id`, `webhook_name` |

The very first import of a library publishes only its `sync.finished`, for the
same reason it posts nothing to Discord.

**Feeds.** `GET /v1/events?after=<id>&types=a,b&limit=` returns
`{"items": [...], "latest_id": n}`, oldest first, behind a key with the
`events:read` scope. `GET /v1/viewer/events?after=<id>` is the same for the
viewer key, limited to the `album.*` and `sync.finished` types. A client
remembers `latest_id` (not just the last item's id) as its next `after`.

**Webhooks** are set on **Settings → Webhooks**: a name, an `http(s)` URL, and
the types to receive (none ticked means every type). Each webhook is a cursor
into the outbox, so:

- A new webhook gets what happens from then on, not the past month.
- Events arrive in order, one `POST` each, at least once. A receiver that
  fails (no answer in 10 s, or anything but 2xx) holds the queue: the same
  event is tried again after 30 s, doubling to at most an hour, and nothing
  after it is sent first. When it answers again it gets everything it missed.
  Five failures in a row raise an operator alert; the first success resolves it.
- Editing a webhook clears its wait, so a fixed URL is tried at once.

Each delivery carries `X-Sendmemes-Event` (the type), `X-Sendmemes-Delivery`
(the event id, to drop a duplicate) and `X-Sendmemes-Signature:
t=<unix time>,v1=<hex>`, where `v1` is the HMAC-SHA256 of `<t>.<body>` under the
webhook's secret (`whsec_…`, shown once when the webhook is made or its secret
rotated). Check it before trusting the body, and reject an old `t`:

```python
import hashlib, hmac, time

def verify(secret: str, header: str, body: bytes, tolerance: int = 300) -> bool:
    parts = dict(p.split("=", 1) for p in header.split(","))
    t = int(parts["t"])
    want = hmac.new(secret.encode(), f"{t}.".encode() + body, hashlib.sha256).hexdigest()
    return abs(time.time() - t) <= tolerance and hmac.compare_digest(want, parts["v1"])
```

The body is `{"id", "type", "created_at", "data"}`. Admin API: `GET /webhooks`,
`POST /webhooks` (`{"name", "url", "event_types": [...], "enabled"}`, answered
with the `secret`), `PATCH /webhooks/:id` (any of those, plus
`"rotate_secret": true`), `DELETE /webhooks/:id`, and `POST /webhooks/:id/test`
(`{"status": 204}`, or `502` with the receiver's error).

### Custom commands

**Settings → Custom commands** adds Discord commands that the bot does not
answer itself: each names a URL, and every call is posted there. Whatever the
service answers is what the bot posts. A command runs as `/name` and as
`!name`, like the bot's own, and can take one text argument (`input`; the `!`
form reads the rest of the line), be limited to members with Manage Channels,
or be switched off. Its name cannot be one of the bot's own, and at most 50 can
be added. An edit reaches Discord's command list within seconds.

The bot posts

```json
{
  "command": "weather",
  "input": "Taipei",
  "user": {"id": "1234", "name": "aaron"},
  "guild_id": "5678",
  "channel_id": "9012",
  "via": "slash",
  "sent_at": "2026-12-19T08:00:00Z"
}
```

`via` is `slash`, `prefix` or `test` (the dashboard's **Test** button). The
request is signed exactly like a webhook delivery, in `X-Sendmemes-Signature`
under the command's own secret (shown once, rotatable), and also carries
`X-Sendmemes-Command`. The service has 10 seconds to answer with a 2xx and
either `{"content": "..."}` as JSON or the text itself as anything else. The
text is trimmed and cut to Discord's 2000 characters; an empty answer posts
"Done.". Links in it unfurl as usual, and it never pings anyone: `@everyone`
in an answer stays text. When the call fails, the channel is told only that
the command could not get an answer; the reason goes to the log and to the
command's row on the dashboard (last status, last error, last call).

Admin API: `GET /custom-commands`, `POST /custom-commands` (`{"name",
"description", "url", "input", "input_required", "manage", "enabled"}`,
answered with the `secret`), `PATCH /custom-commands/:id` (any of those, plus
`"rotate_secret": true`), `DELETE /custom-commands/:id`, and `POST
/custom-commands/:id/test` (`{"status", "content"}`, or `502` with the
service's error).

### Customizing messages

Three layers shape a post, each overriding the one below it **per field**:

| Layer | Where | Sets |
|---|---|---|
| App defaults | Settings page → Message defaults | format, title, body |
| Delivery rule | Schedule page → rule form | format, title, body |
| Album | Albums page → **Config** button (`send_config_json`) | format, title, body |

Because merging is per field, layers combine rather than replace each other —
e.g. plain text by default, one rule that switches to embeds and sets a shared
title, and an album under it that supplies only its own body (inheriting that
rule's title and embed setting).

**Format** — every layer can force embeds on or off (`use_embed`); rules and
albums may also leave it unset to inherit. **Title and body apply either way**:
in embed mode they become the embed title and description, in plain mode a bold
first line and the message text.

An empty title falls back to the album name (embed) or is omitted (plain); an
empty body falls back to the built-in caption.

**Embed options** — when the resolved format is an embed, each layer can also set
`color` (`#rrggbb`), `footer`, `author`, `url` (makes the title a link), and the
`show_image` / `show_thumbnail` / `show_timestamp` toggles. Footer and author
accept the same placeholders. These are ignored in plain-text mode.

Use the **Test** button on the Schedule page to preview exactly what a rule
produces — including `new_album` / `new_files` rules, which otherwise only fire
when a sync finds something.

#### Placeholders

Title, body, footer and author share one placeholder set. These work everywhere:

| Placeholder | Replaced with |
|---|---|
| `{album}` | Album name |
| `{album_id}` | Album id |
| `{shown}` | Number of files **in this message** |
| `{album_images}` / `{album_videos}` / `{album_total}` | How much media the **album** holds |
| `{attr.KEY}` | The album's attribute `KEY` (see below) |
| `{rule}` / `{channel}` | Name of the delivery rule that sent this / the target channel |
| `{date}` / `{time}` / `{datetime}` / `{weekday}` | `2006-01-02` / `15:04` / both / `Monday` |

Album deliveries (scheduled sends and test previews) additionally get:

| Placeholder | Replaced with |
|---|---|
| `{mode}` | The album's send mode |
| `{rating}` | The album's `positive_rating` |
| `{last_sent}` | When this album was last sent |

Discovery notifications (`new_album` / `new_files`) additionally get:

| Placeholder | Replaced with |
|---|---|
| `{new_images}` / `{new_videos}` / `{new_total}` | What this sync just found |

```text
📢 {album} — {shown} of {album_total} · ⭐ {rating}
🆕 {album}: +{new_total} new (now {album_total})
```

Digest rules get their own set — see [Digest rules](#digest-rules).

`{attr.KEY}` reads the album's attributes, the JSON object set on the Albums
page, in an `album.json` (see [Sidecar files](#sidecar-files-and-albumjson)), or
by any service through the admin API. That is how something outside the bot
puts its own words into captions without the bot calling it on every post:
with `{"artist": "Miyazaki", "series": {"name": "Ghibli"}, "tags": ["cats",
"rain"]}`, `{attr.artist}` is `Miyazaki`, `{attr.series.name}` is `Ghibli` and
`{attr.tags}` is `cats, rain`. Text, numbers and `true`/`false` render as they
are and lists of them are joined with commas; nested keys join with dots, four
levels at most, 200 placeholders an album at most. A key the album lacks, or a
value with no text form, stays verbatim like any other unknown placeholder.

A placeholder outside its context — `{new_images}` in a scheduled send, or a
typo — is left in the message verbatim rather than rendering as `0`, so a
mistake is visible instead of quietly wrong. `{album_*}` behaves the same way if
the album's contents cannot be read.

Test sends from the admin UI are prefixed with `[TEST] ` automatically (on the
title, or on the body when there is no title), so they stay recognizable no
matter what the template says.

#### Per-album overrides (`send_config_json`)

Each album carries an optional JSON config, edited with the **Config** button on
the Albums page. Every key is optional; `{}` (or empty) means "use the
defaults".

| Key | Type | Effect | Applies to |
|---|---|---|---|
| `caption` | string | Message body for this album (placeholders above still work) | all modes |
| `title` | string | Headline for this album | all modes |
| `use_embed` | bool | Force embed (`true`) or plain text (`false`); omit to inherit | all modes |
| `nsfw` | bool | Prefixes attachment filenames with `SPOILER_`, so Discord blurs them | all modes |
| `batch_size` | int | Images per message | `Random`, `Order`, `Custom` (`Single` and `Video` send one by definition) |
| `ordered` | bool | Natural filename order instead of random | `Custom` |
| `include_cover` | bool | `false` drops the cover from the batch | `Custom` |

Send a few more images from one album, leaving everything else alone:

```json
{ "batch_size": 5 }
```

Blur an adult album and give it its own caption:

```json
{ "nsfw": true, "caption": "⚠️ NSFW — {album}" }
```

Give one album its own headline and drop back to a plain message, inheriting
everything else:

```json
{ "title": "📌 Pinned pick", "use_embed": false }
```

Post a fixed, cover-less run of pages in filename order:

```json
{ "ordered": true, "include_cover": false, "batch_size": 8 }
```

`ordered` and `include_cover` are only read by the `Custom` send mode, so switch
the album to `Custom` when you need them; `caption` and `nsfw` apply in every
mode, and `batch_size` in every mode that sends a batch. An album is the top
style layer, so its `caption` and `title` win over the rule's.

### Digest rules

A rule with `trigger_type: "digest"` posts a recap on its `send_interval` (a Go
duration such as `168h`, or a cron expression such as `0 9 * * 1` for Monday
09:00) instead of an album. It honors the rule's album scope and message style
like any other rule; `history_size` does not apply.

Each digest covers the time since the rule's previous digest. The first one
after a start (and every one after a restart, since the bot keeps that marker in
memory) reaches back to the schedule's previous tick: one interval for a
duration, the previous cron time for a cron expression. A digest that fails to
post leaves the marker where it was, so the next one still covers that period.

A period in which nothing arrived still posts ("Nothing new this time.", plus
the top albums and library totals): a digest that silently skips a week cannot
be told apart from a bot that stopped working. The **Test** button posts the
digest of the period so far without moving the marker.

With no title or body configured a digest uses a built-in layout (embed by
default): a `📰 Digest · {period}` headline, a line of what arrived, the new
albums, the existing albums that grew, the top rated, and the library totals.
Its placeholders:

| Placeholder | Replaced with |
|---|---|
| `{period}` | The period, e.g. `12/05 – 12/12` (clock times when it is under a day, years when it crosses one) |
| `{period_start}` / `{period_end}` | Its bounds, `2006-01-02 15:04` |
| `{new_album_count}` | Albums created in the period |
| `{new_image_count}` / `{new_video_count}` / `{new_file_count}` | Files that arrived in the period, in new and existing albums alike |
| `{new_albums}` | One line per new album with what it holds, at most 10, then `…and N more` |
| `{updated_album_count}` / `{updated_albums}` | Existing albums that gained files, and the same kind of list with what each gained |
| `{sent_album_count}` | Albums that had a scheduled post in the period |
| `{top_albums}` | The 5 best-rated albums in scope, `1. Name (rating)` per line; albums nobody has reacted to are left out |
| `{library_albums}` / `{library_images}` / `{library_videos}` / `{library_total}` | What the rule's scope holds now |
| `{rule}` / `{channel}` / `{date}` / `{time}` / `{datetime}` / `{weekday}` | As everywhere else |

An empty list renders as `none`. Album placeholders (`{album}`, `{rating}`, …)
are not part of a digest and stay verbatim. Dates are shown in the bot
process's time zone, the same one cron schedules use.

```text
Week of {period}: {new_album_count} new albums, +{new_file_count} files
{new_albums}
```

Each digest is recorded in `task_runs` with source `digest`.

### Album catalogs

A rule with `trigger_type: "catalog"` turns a Discord **forum** (or media)
channel into a catalog of the library: one post per album, named after the
album. Its `channel_id` is the forum; `album_filter` decides which albums get a
post, `message_style` how each post's first message reads, and `send_mode` its
shape (empty for each album's own mode; `Video` is refused, since albums
without a clip would get no post). The first message is the album delivered as
a scheduled send would deliver it, so the forum's gallery view shows each
album's cover and its **Full album** button posts the rest of the album into
the same post.

- **New albums** — a sync that discovers an album opens its post. The first
  import of an empty database is left alone, as notifications are.
- **New files** — go into the album's post, worded like a `new_files`
  discovery post in the app-default style. An album without a post gets one
  instead. A post deleted on Discord is noticed here and opened again.
- **Renames** — a renamed album renames its posts and re-tags them.
- **Existing albums** — the backfill (**Post existing albums** in the rule
  editor or the rule's menu, or `POST /v1/admin/delivery-rules/:id/catalog-backfill`)
  posts every album in scope that holds a file and has no post yet, oldest
  first, one every two seconds and without notifications. It checks first
  that the channel is a forum and that the bot may post there, and stops
  after three failures in a row or when the server reaches Discord's limit on
  active threads; running it again picks up where it stopped.

**Tags.** A post gets every forum tag named after one of the album's folders
(root first, case-insensitive, at most five), so create tags named after the
folders you want to browse by — `梗圖`, `麥塊`, `Crawler`. The bot never creates
tags. A moderated tag is applied only when the bot has Manage Threads. In a
forum that requires a tag, an album none of whose folders has one is skipped
and named in the run log.

**Posts belong to the forum, not the rule** (`catalog_posts`, keyed by forum
and album): two rules aimed at one forum share their posts, and pointing a rule
at another forum starts that forum's catalog from scratch. A reaction on a
post's first message raises the album's rating, for as long as the post exists,
under the same `rating_emojis` option as scheduled posts.

**Permissions** in the forum: View Channel, Send Messages (opening a post),
Attach Files, Embed Links for embed styles, Send Messages in Threads (new files
and the Full album button) and Add Reactions; Manage Threads only for moderated
tags. Every backfill and every sync that changed a catalog is recorded in
`task_runs` with source `catalog`; a failed post fails the run and raises an
alert.

Any album delivery aimed at a forum opens a post rather than failing, so a
`scheduled` or `new_album` rule can point at one too — each send then becomes
its own post, with no catalog bookkeeping.

### Media sources

`MEDIA_SOURCE` selects where the bot syncs media from:

- `pcloud` (default) — walks the pCloud folder IDs in `CLOUD_MAIN_FOLDER_ID`.
  Needs `PCLOUD_ACCESS_TOKEN` or `PCLOUD_USERNAME`/`PCLOUD_PASSWORD`.
- `local` — walks `MEDIA_LOCAL_ROOT`, a directory laid out as
  `<album name>/<file>` (nesting under an album folder is fine; files placed
  directly under the root, with no album folder, are skipped). No account
  needed — just mount a folder (`./media:/media` in `docker-compose.yml`) and
  set `MEDIA_SOURCE=local`. Files are served back to Discord/the dashboard via
  a read-only `GET /media/*` route (see below), so `HTTP_PUBLIC_URL` must be
  reachable from wherever the bot's HTTP server is exposed.
- `http` — reads a JSON index from `MEDIA_HTTP_INDEX_URL`, for a library that
  lives anywhere else: a static file beside a CDN, a script over S3, a small
  service in front of a NAS. `MEDIA_HTTP_TOKEN`, when set, is sent as
  `Authorization: Bearer …` with the index requests and nothing else.

  ```json
  {
    "files": [
      {"path": "Media/Cats/cat1.jpg", "url": "https://cdn.example.com/cats/cat1.jpg",
       "size": 182344, "version": "\"5f2a…\"", "thumb_url": "https://cdn.example.com/cats/cat1-small.jpg"},
      {"path": "Media/Cats/album.json", "url": "/files/cats/album.json", "version": "2026-12-19T08:00:00Z"}
    ],
    "next": "/index.json?page=2"
  }
  ```

  `path` places a file the way a folder tree would: the library root's name,
  the folders, the file name. The folder holding a file is its album, and a
  file directly under the root has none and is skipped. `url` is where the
  bytes come from, absolute or relative to the page that lists it, and it must
  work without credentials, since Discord uploads are fetched with a plain GET
  (a signed URL is fine). The rest is optional: `size`; `version`, which
  changes with the content (an ETag, a modification time) so a sidecar file is
  read again only when it changes; `id` and `folder_id`, stable identifiers
  that let a renamed file or folder keep its album; `share_url`, a permanent
  link for where one must outlive the request (a video too large to upload),
  `url` by default; and `thumb_url`, a small still for grids, the original by
  default. `next` links the next page. Every sync reads the whole index again,
  and an index that cannot be read fails the sync without touching the library.

### Admin REST API (`/v1/admin/*`, gated by `X-Admin-Key`)

- Albums CRUD (`/albums`) — including per-album `send_mode` (delivery type),
  `send_config_json` (Custom mode overrides), `display` (how sendmemes-web
  shows the album: `auto`, `grid`, `reader` or a viewer plugin's renderer id;
  `auto` follows the send mode, so `Order` reads as a comic) and `attributes`
  (a free-form JSON object of at most 16 KB for the viewer and its plugins, a
  top-level key per plugin by convention; the bot stores it and never reads
  it). An update that leaves `display` or `attributes` out keeps the album's own
- Batch album edit (`PATCH /albums/batch`) — `{"ids": [...], "send_mode":
  "Single", "config": {"nsfw": true, "batch_size": 0}}` lays one change over
  up to 500 albums. `send_mode` omitted or empty keeps each album's own;
  `config` is merged into each album's send config field by field: a key
  present replaces that field, a key absent keeps it, `null` resets an
  inherit-able field (`use_embed`, `include_cover`, `show_*`) and a zero value
  clears the rest. An unknown key, a wrong type or an id that does not exist
  is a `400`, and every album is checked before any is written, so a rejected
  batch changes nothing. `display` sets every album's display, and
  `attributes` is merged one top-level key at a time (`null` removes a key).
  One audit entry (`album.batch_update`) covers the batch
- Images CRUD (`/images`, optional `album_id` scope; rows carry `kind` and
  `size_bytes`). Soft-deleted rows are hidden unless `include_deleted=1`, as
  missing albums are on `/albums` unless `include_missing=1`. The text read
  off a picture filters it with `filter_field=text&filter_q=...`
- Text in pictures ([Text in pictures](#text-in-pictures-ocr)):
  `GET /image-text/status` (how many pictures are read, with text, failed,
  given up, corrected and still waiting, plus the last run),
  `POST /image-text/reset` (`{"scope": "failed"}`, the default, queues failed
  and given-up pictures again; `"all"` re-reads everything not corrected by
  hand; `{"image_ids": [...]}` re-reads just those pictures, up to 500, still
  keeping hand-corrected text) and `GET`/`PATCH /images/:id/text` (`{"text": "..."}`) to read or
  correct one picture's text. Both writes go to the audit trail
- Delivery rules CRUD (`/delivery-rules`) — including per-rule
  `message_style` (format, title, body and the embed options), `album_filter`
  and `selection` (`uniform` or `rating`; omitted or empty means `uniform`,
  anything else is a `400`) and `send_mode` (a scheduled or catalog rule's
  post format: empty for each album's own, or one of the album send modes;
  anything else is a `400`, `Video` is a `400` on a catalog, and it is cleared
  on every other trigger)
- Catalog backfill (`POST /delivery-rules/:id/catalog-backfill`) — queues a job
  that posts every album a [catalog](#album-catalogs) rule's forum has no post
  for yet; its result is `{pending, posted, failed, stopped}`. `404` for an
  unknown rule, `400` for a rule that is not a catalog
- Rule preview (`GET /delivery-rules/:id/preview?count=5`) — what a rule will
  do next: its next `count` fire times (any rule with a `send_interval`;
  `interval_error` when it does not parse), how many albums its filter covers
  (`albums_in_scope`), and for a scheduled rule the history window its next
  draw skips (`recent`, global `last_sent_at` order, `history_size` long),
  how many albums remain `eligible_albums`, for a catalog rule how many albums
  with files have no post yet (`catalog_unposted`), and up to 20 `candidates` with
  each one's `probability` under the rule's `selection`, most likely first.
  When the window covers every album in scope, `eligible_albums` is 0 and the
  candidates are the fallback pool the reset window draws from
- Schedule preview (`GET /schedule/next-runs?interval=<string>&count=5`) —
  `{valid, error, description, next_runs}` for a duration or cron string, as if
  it started now; `count` is 1–20. An interval that does not parse is still a
  `200` with `valid: false`, since the rule editor asks on every keystroke
- Sync settings read/update (`/sync-settings`) and manual sync
  (`/sync/trigger-now`)
- Build metadata (`GET /meta`) — the send modes, trigger types, selections and
  caption placeholders (per context, with help and sample values) this build
  knows. The dashboard renders its menus and placeholder hints from it, so they
  cannot drift from what the bot accepts
- Runtime options (`GET /options`, `PATCH /options`) — settings kept as one JSON
  document in `app_settings.options`. A `PATCH` replaces only the keys it
  sends; an unknown key is a `400`, so a typo is reported rather than dropped.
  Today: `rating_emojis` (list, empty = any reaction rates an album),
  `viewer_displays` (the renderers the viewer sites' plugins register, as
  `{value, label, help}`, so the album editor can offer them by name) and
  `album_attributes_schema` (a JSON Schema the album editor builds its
  attributes form from; stored, not enforced), `sidecar_files` and
  `album_merge_paths` (see [Sidecar files](#sidecar-files-and-albumjson) and
  [Reorganizing the media library](#reorganizing-the-media-library))
- An album's sidecar files, content included (`GET /albums/:id/files`)
- Manual scheduled send (`/schedule/trigger-now`) and per-album test send
  (`/albums/:id/send-test`) — both take an optional `channel_id`, falling back
  to the first enabled scheduled rule, and both run as background jobs
  (`GET /jobs`)
- Sync activity feed (`/sync-events`) — paginated events for the dashboard
  Activity page: content discovered, files and folders removed, folders renamed
- Run log (`/task-runs`, plus `/task-runs/sources` for the filter) — the
  Logs page's durable history, filterable by `source` and `status`
- Operator alerts (`GET`/`PUT /alert-settings`, `POST /alert-settings/test`) —
  see [Operator alerts](#operator-alerts)
- Aggregated system status (DB ping + Discord session + sync interval + rule
  count + next scheduled run + last sync time + album/image/video counts) at
  `/system/status`
- Overview (`GET /overview?tz=Asia/Taipei`) — the dashboard's front page in one
  call: today's sends in `tz` (done, failed, running and still to come, with
  the albums the next draw is most likely to pick), the runs that failed in the
  last 7 days, health, library totals with today's new files, a 7-day daily
  series and the latest sync events
- Library stats (`GET /stats?days=30&tz=Asia/Taipei`) — the dashboard's
  statistics page in one call: library totals, per-folder totals grouped at
  the shallowest level of the albums' source paths that splits the library in
  two or more (one group per root with several roots, the folders inside the
  root with one; `(none)` for albums with no recorded path),
  a zero-filled `daily` series of `days` entries (1–365, default 30) ending
  today in `tz` (an IANA zone, default UTC; anything else is a `400`) with new
  images and videos, successful scheduled sends, sync runs and failed runs,
  the ten top-rated and ten least-recently-sent albums (never-sent first), and
  the album count per `send_mode`. Deleted files are left out everywhere and
  missing albums everywhere but `library.missing_albums` (a sync deletes a
  missing album's files anyway); the run counts come from `task_runs`, so days
  older than its 30-day retention read 0
- Audit trail in `admin_audit_logs` (actor from `X-Admin-Actor`, otherwise
  `api_key`), readable at `GET /audit-logs?offset=0&limit=50&action=&target_type=`
  (the paginated envelope, newest first; `metadata` is always an object) and
  `GET /audit-logs/actions` (`{"actions": [...]}`, the distinct actions
  recorded so far, for the filter)
- External pages (`GET /ext`, `POST /ext/:name/ticket`) — the pages of
  `EXT_PAGES` (`{"pages": [{name, title, path}]}`, empty when none), and a
  one-minute address that opens one in the dashboard; see
  [Pages of other services](#pages-of-other-services-in-the-dashboard)

List endpoints return a paginated envelope and embed a resolved
`preview_url` per row so the dashboard can render thumbnails without extra
round-trips. Album previews use a pCloud `getpubthumb` thumbnail derived from
the file's permanent public share link, so they load from any browser; image
rows still use temporary `getfilelink` URLs, which are bound to the bot
container's IP:

```json
{ "items": [...], "total": 0, "offset": 0, "limit": 50 }
```

### Viewer API (`/v1/viewer/*`)

What [sendmemes-web](https://github.com/AaronCheng1996/sendmemes-web), the site
for browsing the collection, reads the library through. It is gated by
`VIEWER_API_KEY`, a third credential next to the admin and ingest keys and
read-only by construction: the routes behind it list albums and media and like
an album, and nothing else. No send config, folder id or public link leaves the
server; the one exception is `nsfw`, which the site needs to keep those albums
apart.

Files are streamed **through the bot**, because pCloud's download links are
bound to the IP that requested them. Media URLs carry their own HMAC signature
and expiry; rotating `VIEWER_API_KEY` revokes them all. Byte ranges are
forwarded, which is what lets a video seek. See
[docs/viewer-api.md](docs/viewer-api.md).

| Route | Purpose |
|---|---|
| `GET /v1/viewer/albums` | Album cards, each with its `nsfw` flag, its resolved `display` (`grid`, `reader` or a renderer id; never `auto`) and its `attributes` when it has any: `sort` = `recent`/`popular`/`name`/`size`, `q`, `ids`, `offset`, `limit` |
| `GET /v1/viewer/albums/random` | `{ "id": n }` of a random album |
| `GET /v1/viewer/albums/:id` | One album with all of its media, cover first, then natural filename order, and its sidecar `files` (`name`, `size`, `updated_at`, `has_content`, `error`) |
| `GET /v1/viewer/albums/:id/files/:name` | One sidecar file's text, as `application/json` for `.json` and `text/plain` otherwise; `404` when the album has no such file or its content is not kept |
| `GET /v1/viewer/albums/:id/files/:name/raw` | One sidecar file's bytes, streamed from the media source whatever their size, with `Range` forwarded (`206`, `416`). Served by extension as a media type, `application/json`, `text/plain` for `.txt`, or `application/octet-stream`, never as what the source called it |
| `POST /v1/viewer/albums/:id/like` | +1 `positive_rating` |
| `GET /v1/viewer/feed?limit=` | Random files from across the library |
| `GET /v1/viewer/search?q=&offset=&limit=` | Pictures whose [text](#text-in-pictures-ocr) contains `q`, newest first: `{id, album_id, text}` in the paginated envelope. Case, spaces and full-width forms do not matter, and Traditional finds Simplified |
| `GET /v1/viewer/media/:id/:variant` | The signed media proxy (no key header; URLs come from the routes above) |

### Other endpoints

- `GET /healthz` — liveness probe
- `GET /metrics` — Prometheus, when `METRICS_ENABLED=true`
- `GET /media/*` — serves files under `MEDIA_LOCAL_ROOT`, only registered
  when `MEDIA_SOURCE=local`; not behind `X-Admin-Key` since Discord's CDN and
  the dashboard both need to fetch it anonymously

## Configuration

All configuration is driven by environment variables (see `.env.example`,
grouped into required/optional blocks).

Highlights:

| Variable | Purpose |
|---|---|
| `HTTP_PORT`, `HTTP_PUBLIC_URL` | HTTP server bind/port and external base URL used in resolved preview URLs |
| `POSTGRES_*` / `PG_URL` | PostgreSQL connection (PG_URL takes precedence) |
| `ADMIN_API_KEY` | Required for every `/v1/admin/*` request and for the UI sign-in |
| `VIEWER_API_KEY` | Read-only key for sendmemes-web (`/v1/viewer/*`); unset disables it |
| `WEB_NSFW_FOLDERS`, `WEB_CACHE_THUMB_MB`, `WEB_CACHE_MEDIA_MB`, `WEB_CACHE_WARM`, `WEB_PUSH`, `WEB_PUSH_CONTACT` | sendmemes-web's settings (see [Viewing site](#viewing-site) and `.env.example`) |
| `HTTP_WRITE_TIMEOUT` | Longest a single response may take to write (default `10m`); sendmemes-web streams videos through the bot |
| `EXT_PAGES` | Pages of other services the dashboard shows, served through the bot at `/v1/ext/<name>/`: a JSON list of `{name, title, url, key}`, `key` optional (see [Pages of other services](#pages-of-other-services-in-the-dashboard)) |
| `TZ` | Time zone the bot reads cron schedules in, and the one digest periods and the `{date}`/`{time}` placeholders are shown in (the compose files default it to `Asia/Taipei`; unset, it is UTC). The image carries its own zone data. Changing it moves every cron rule: `0 20 * * *` means 20:00 in this zone |
| `DISCORD_TOKEN`, `DISCORD_APPLICATION_ID`, `DISCORD_GUILD_ID` | Discord bot identity |
| `DISCORD_CHANNEL_ID`, `DISCORD_SEND_INTERVAL`, `DISCORD_SEND_HISTORY_SIZE` | Seed the default **scheduled** delivery rule (once, when `delivery_rules` is empty) |
| `DISCORD_NOTIFY_CHANNEL_ID` | Seeds default **new_album** + **new_files** rules (once, when `delivery_rules` is empty; empty = no notify rules) |
| `DISCORD_ALERT_CHANNEL_ID` | Channel for [operator alerts](#operator-alerts), used while none is set on the Settings page (empty = no alerts unless one is set there) |
| `ALBUM_DEFAULT_SEND_MODE` | Default `send_mode` for albums created by sync and admin creates that omit one (`Order`/`Random`/`Single`/`Video`/`Custom`, default `Random`) |
| `DISCORD_UPLOAD_LIMIT_MB` | Per-message attachment budget, and the floor for it — a server's Boost tier raises it automatically (default `20`; see [Upload budget](#discord-side)) |
| `FULL_ALBUM_PAGE_THRESHOLD`, `FULL_ALBUM_PAGE_SIZE` | Albums over the threshold post one page at a time behind a button (defaults `200` / `100`; threshold `0` disables paging) |
| `MEDIA_SOURCE` | `pcloud` (default), `local` or `http` — see [Media sources](#media-sources) |
| `MEDIA_LOCAL_ROOT` | Directory walked/served when `MEDIA_SOURCE=local` (default `/media`) |
| `MEDIA_HTTP_INDEX_URL`, `MEDIA_HTTP_TOKEN` | The JSON index read when `MEDIA_SOURCE=http`, and the bearer token sent with it |
| `ALBUM_COVER_NAMES` | Comma-separated file names, without extension, that mark an album's cover image, any case (default `cover,_cover`) |
| `PCLOUD_ACCESS_TOKEN` *or* `PCLOUD_USERNAME` + `PCLOUD_PASSWORD` | pCloud authentication (only when `MEDIA_SOURCE=pcloud`). `PCLOUD_TOKEN_TYPE=session` (default, sent as `auth=`) or `oauth` (sent as `access_token=`); pCloud's API does not support 2FA |
| `CLOUD_MAIN_FOLDER_ID` | Comma-separated pCloud folder IDs holding album subfolders |
| `PCLOUD_API_ENDPOINT` | `https://api.pcloud.com` (US) or `https://eapi.pcloud.com` (EU) |
| `PCLOUD_SYNC_INTERVAL` | Seeds `app_settings.sync_interval` (once); afterwards editable at runtime from the Settings page |
| `METRICS_ENABLED` | Toggle the Prometheus metrics handler |

## Running locally

The repository ships with a Docker Compose stack that runs PostgreSQL, the
bot, the admin dashboard, and an Nginx reverse proxy — one command gets the
full stack:

```sh
git submodule update --init --recursive
cp .env.example .env
# Fill in DISCORD_*, ADMIN_API_KEY, and either PCLOUD_* or MEDIA_SOURCE=local
# (+ ./media:/media in docker-compose.yml, see Media sources above) in .env
docker compose up -d --build
docker compose logs -f app
```

The bot's API is at `http://localhost:8080`, the dashboard at
`http://localhost:8081` (sign in with `ADMIN_API_KEY`) and the viewing site at
`http://localhost:8082` (see [Viewing site](#viewing-site)); `*.lvh.me` publicly
resolves to `127.0.0.1`, so Nginx's `http://app.lvh.me` route also works
with no `/etc/hosts` changes.

To run just the database and the Go binary on the host (good for debugging):

```sh
make compose-up   # postgres only
make run          # builds with the migrate tag and runs cmd/app
```

The bot runs database migrations automatically when built with the `migrate`
build tag (already enabled in the Dockerfile and `make run`).

`docker-compose.external-db.yml` is an alternate compose file for deploying
against an already-running external Postgres + reverse-proxy network (the
author's own homelab layout) instead of the self-contained stack above; most
people should stick with the default `docker-compose.yml`.

## Backups

Both compose files run a `backup` service (`postgres:15-alpine`) that dumps the
database once a day with `pg_dump -Fc` to
`${BACKUP_DIR:-./backups}/sendmemes-<YYYYMMDD-HHMMSS>.dump` and prunes dumps
older than `BACKUP_KEEP_DAYS`. Pruning happens only after a good dump, so a run
of failures never eats the last good copies. Its script is inline in the
compose file; there is nothing else to deploy.

| Variable | Default | |
|---|---|---|
| `BACKUP_TIME` | `04:00` | When to dump, `HH:MM` in the container's `TZ` |
| `TZ` | `Asia/Taipei` | Time zone of `BACKUP_TIME` and of the file names (the same variable sets the bot's) |
| `BACKUP_KEEP_DAYS` | `14` | Dumps older than this are deleted |
| `BACKUP_DIR` | `./backups` | Host folder the dumps land in (bind mount) |
| `BACKUP_INGEST_KEY` | `INGEST_API_KEY` | Key used to report runs; set it if the ingest key was rotated on the dashboard |
| `BACKUP_REPORT_URL` | the bot's `/v1/runs` | Where runs are reported |

Every run is reported to the run log as source `backup`, task `daily` (file
name, size and pruned count in its detail), so it shows on the Logs page and a
failed one raises an [operator alert](#operator-alerts). Without an ingest key
the backup still runs, it just is not reported.

Run one now, outside the schedule:

```sh
docker compose exec backup backup-now
```

**Restoring.** Stop the bot so nothing writes while the data is replaced, then
restore into the existing database from inside the backup container (it has
the client tools and the credentials):

```sh
docker compose stop app
docker compose exec backup sh -c \
  'pg_restore --clean --if-exists --no-owner -d "$PGDATABASE" /backups/sendmemes-20261212-040000.dump'
docker compose start app
```

`--clean --if-exists` drops each object before recreating it, so the database
ends up exactly as dumped, migration version included; the bot applies any
newer migrations when it starts. For `docker-compose.external-db.yml` add
`-f docker-compose.external-db.yml` to each command. A dump also restores into
an empty database (`createdb` first) to inspect it without touching the live
one. Keep the backup image's major version at or above the server's — pg_dump
refuses to dump a newer server.

## Text in pictures (OCR)

Both compose files run an `ocr` service (image `sendmemes-ocr`, built from
`ocr/`) that reads the text in every picture, so the viewing site can find a
meme by what it says. It runs [RapidOCR](https://github.com/RapidAI/RapidOCR)
on the same machine: no picture goes to an outside service, and onnxruntime's
usage telemetry, which is on by default, is switched off
(`ORT_DISABLE_TELEMETRY=1`). Videos are not read.

It is an ingest client of the bot, like the backup service. It asks the bot
which pictures are still unread, fetches each one through the bot, and sends
the text back; the bot stores it in `image_texts` and does the searching. The
worker keeps no state, so it can be restarted or rebuilt at any time.

| Variable | Default | Purpose |
|---|---|---|
| `OCR_MODEL` | `v6-small` | `v6-small` (PP-OCRv6 small) or `v5-mobile` (PP-OCRv5 mobile: about twice as fast, drops the odd character). The image carries both |
| `OCR_INTERVAL` | `5m` | How often to look for unread pictures. A full batch goes straight on to the next one |
| `OCR_BATCH` | `100` | Pictures per batch, which is one row in the run log |
| `OCR_MIN_SCORE` | `0.5` | Text the recognizer is less sure of than this is dropped |
| `OCR_THREADS` | `1` | onnxruntime threads. The compose files cap the container at one CPU and 1 GB |
| `OCR_INGEST_KEY` | `INGEST_API_KEY` | Set it if the ingest key was rotated on the dashboard |
| `OCR_BOT_URL` | the bot's container | Where the bot is |

Each picture is read at no more than 1280 px on its longest side (the first
frame of a GIF, transparency flattened onto white), and its text boxes are
joined into lines in reading order. A picture more than three times as long as
it is wide, such as a long screenshot, keeps its width and is read in
overlapping 1280 px tiles instead, which keeps its text legible and the reader
within its memory limit. If the reader is ever killed while reading a picture,
that picture is recorded as failed when the container restarts, so it cannot
block the queue. Simplified Chinese also gets a Traditional
copy (OpenCC `s2twp`), so either script finds it. Search ignores case, spaces
and full-width forms, because OCR splits and spaces text unpredictably.

**How long it takes.** On one core a picture takes 1.5 to 3 seconds, so a
library of 5,000 pictures takes a few hours the first time; after that only new
uploads are read. Progress is on the dashboard's Settings page. Every batch
that had work is one row in the run log (source `image_text`); a pass with
nothing to do writes nothing.

**When a picture fails.** A file that is not a readable image is recorded as
failed, tried three times in all and then given up; it never fails the run.
Three pictures in a row that the media source could not deliver, or that the
recognizer failed on, stop the batch and fail the run, which raises an alert:
that usually means pCloud is down. Those pictures count their attempt too, so a
file the source can never deliver is given up instead of blocking the queue.
**Retry failed** on the Settings page queues failed and given-up pictures
again; **Read everything again** is for after changing `OCR_MODEL`. To redo
just a few, tick them on the Images page and use **Read text again**. Text
corrected by hand on the Images page is never overwritten.

**Why this model.** Measured on 44 memes from a real library (Traditional and
Simplified Chinese, English, Japanese, screenshots of posts), one thread on a
laptop:

| Setup | Per picture | What it read |
|---|---|---|
| PP-OCRv6 small at 1280 px (default) | 2.7 s | The same text as at 2000 px in 39 of 44; the rest differ only in stray marks on pictures without text |
| PP-OCRv6 small at 2000 px | 7.1 s | The best: near-perfect English and Traditional Chinese, Simplified as written |
| PP-OCRv5 mobile at 2000 px | 3.4 s | Close, but drops characters: 可以畫隻兔拿著巨化 for 可以畫一隻兔子拿著巨大化 |
| PP-OCRv4 mobile, `chinese_cht`, at 2000 px | 3.0 s | Garbled Chinese and English |

In the container, limited to one CPU, the default took about 1.5 s a picture.
A bump of rapidocr or onnxruntime in `ocr/requirements.txt` can change what
gets read, so compare again before taking one. `docker build ./ocr` reads a
test line with every model and fails if it cannot; that is also what bakes the
models into the image, so a running container never downloads one.

The worker's side of the API, behind `INGEST_API_KEY` or a key with the
`image-text:work` scope:

| Route | Purpose |
|---|---|
| `GET /v1/image-text/pending?limit=100` | `{items: [{image_id, name}], remaining}`: pictures never read, or failed fewer than three times, newest first. Videos, deleted files and missing albums are left out |
| `GET /v1/image-text/media/:id` | The original file, streamed through the bot; `502` when the media source could not deliver it |
| `PUT /v1/image-text/:id` | `{status, text, text_hant, engine, error}` with `status` `done` or `failed`; returns `{saved}`, which is false for a picture whose text was corrected by hand |

## Annotation workers

OCR is one case of a general pattern: a worker outside the bot looks at each
file and reports what it found. Any number of workers can do the same for
their own *kind* of annotation (`tags`, `nsfw`, `characters`, a translation)
through `/v1/annotations/<kind>/*`, behind a key with the `annotations:work`
scope (Settings → API keys). The single ingest key does not open these
routes.

A kind is any id of lower-case letters, digits, `.`, `_` and `-`; the first
result saved under it creates it. The bot stores each result's `data`, a JSON
object of the worker's own design, and never reads it. What it does with a
result:

- `text`, when the worker sets it, is searched by the viewer's text search
  together with the text read off pictures, so tags typed into the search box
  find their pictures.
- The viewer API lists an album's results (`GET
  /v1/viewer/albums/:id/annotations?kind=tags`), which is how the viewer
  site's plugins read them.
- The dashboard shows each kind's progress and can have the workers start a
  kind over (Settings → Annotations).

| Route | Purpose |
|---|---|
| `GET /v1/annotations/:kind/pending?limit=100&media=image` | `{items: [{image_id, album_id, album_name, name, media_kind, size}], remaining}`: files with no result of this kind, or failed fewer than three times, newest first. `media` is `image` (default), `video` or `all` |
| `GET /v1/annotations/media/:id` | The original file, streamed through the bot |
| `PUT /v1/annotations/:kind/:id` | `{status, data, text, worker, error}` with `status` `done` or `failed`; `data` is a JSON object up to 64 KiB, `text` up to 8000 characters. Returns the stored result |

A worker's loop, in full:

```python
while True:
    batch = get(f"/v1/annotations/tags/pending?limit=50").json()["items"]
    if not batch:
        sleep(600); continue
    for f in batch:
        body = get(f"/v1/annotations/media/{f['image_id']}").content
        try:
            tags = tag(body)
            put(f"/v1/annotations/tags/{f['image_id']}",
                json={"status": "done", "data": {"tags": tags}, "text": " ".join(tags), "worker": "tagger-1"})
        except Exception as e:
            put(f"/v1/annotations/tags/{f['image_id']}", json={"status": "failed", "error": str(e)})
```

The admin side: `GET /v1/admin/annotations` (each kind's done, failed and
given-up counts), `POST /v1/admin/annotations/:kind/reset` with `{"scope":
"failed"}` (default) or `"all"`, and `GET /v1/admin/images/:id/annotations`.

## Database migrations

`migrations/` holds incremental, ordered SQL files
(`00000N_<name>.{up,down}.sql`); `000001_init` is the baseline schema and the
files after it layer on top. They apply automatically when the bot is
built with the `migrate` build tag (the default in the Dockerfile and
`make run`). To reset a dev database from scratch:

```sh
make db-reset       # drops everything, reapplies every migration in order
```

Add new schema changes as a new migration file
(`make migrate-create name=<title>`) — existing, already-applied migrations
are never edited once the project has real data.

## Admin UI (frontend)

The Vue 3 dashboard lives in the `ui/` submodule. `docker compose up` already
builds and serves it (see Running locally above); for hot-reload development
instead, run it directly from the repo root (see `ui/README.md` for more):

```sh
cd ui
npm install
npm run dev   # http://localhost:5173 by default
```

Sign in with the `ADMIN_API_KEY` you set in `.env`. The key is held only in
the browser's `sessionStorage`.

**Serving it over https.** Put both containers behind one reverse proxy so
they share an origin: send `/v1/` and `/healthz` to the bot and everything
else to the UI, then sign in with that same https address as the API base.
Without that, an https dashboard talking to a plain-http API is blocked by the
browser as mixed content, and the admin key would cross the network in clear
text. nginx, with the ports `docker-compose.external-db.yml` publishes (bot on
8090, UI on 8091; the default compose file uses 8080 and 8081):

```nginx
location /v1/      { proxy_pass http://127.0.0.1:8090; proxy_buffering off; proxy_read_timeout 600s; }
location = /healthz { proxy_pass http://127.0.0.1:8090; }
location /         { proxy_pass http://127.0.0.1:8091; }
```

### Pages of other services in the dashboard

A tool of your own with a web page (a review queue, a curation page) can sit
in the dashboard's navigation without a port or address of its own. List it
in `EXT_PAGES`, in `.env` as it stands (no quotes around the list):

```ini
EXT_PAGES=[{"name":"curator","title":"Curator","url":"http://curator:8080"}]
```

The bot serves it at `/v1/ext/curator/`, passing every request under that
path to `http://curator:8080/` (a path in `url` is kept as the base), and
the dashboard shows it in a frame under the page's title. One page gets an
entry of its own before Settings; several share a "Pages" group. A mistake
in the list stops the bot at start.

The frame cannot send the admin key, so opening the page asks the bot for a
ticket (`POST /v1/admin/ext/:name/ticket`, behind the key) that is good for
one minute. The bot trades it for an HttpOnly cookie scoped to the page's
path, good for 12 hours, and checks that cookie on every request. Both are
signed with a key derived from `ADMIN_API_KEY`, so changing the admin key
ends every session; without an admin key no page opens.

What the service receives:

- The request as the browser sent it, body still encoded, without the bot's
  session cookie and without any of its credentials (`X-Admin-Key`,
  `X-API-Key`, `X-Ingest-Key`, `X-Viewer-Key`, `Authorization`). Its own
  cookies pass through.
- `X-Forwarded-Prefix: /v1/ext/<name>`, plus `X-Forwarded-Proto`, `-Host` and
  `-For`. Links in the page should be relative, or built on the prefix. A
  redirect to an absolute path or to the service's own address is put back
  under the prefix.
- The answer is streamed back as it comes, so the page may serve large files.
  WebSockets are not passed through.

The service has no sign-in of its own and is reached over the compose
network, where anything else on that network could reach it too. Give the
page a `key` and the bot sends it with every request as
`Authorization: Bearer <key>` (in place of the browser's, which is withheld);
the service then refuses whatever lacks it. The key never reaches the
browser or the dashboard's list:

```ini
EXT_PAGES=[{"name":"curator","title":"Curator","url":"http://curator:8080","key":"<long random string>"}]
```

The page runs on the dashboard's origin, so it can do anything the dashboard
can: list only services you run yourself. If it needs the bot's data, it
should use a key of its own (an [annotation worker](#annotation-workers)
key, the viewer key) rather than the admin key.

## Viewing site

[sendmemes-web](https://github.com/AaronCheng1996/sendmemes-web), in the `web/`
submodule, is where the collection is looked at rather than managed: a feed of
daily picks to swipe through, and the albums. It keeps its own cache, so a file
is fetched from pCloud once, and its own accounts, so friends can be let in. To
turn it on:

1. Set `VIEWER_API_KEY` in `.env` to any long random string.
2. `docker compose up -d --build`, then open the `/join#...` path from
   `docker compose logs web` on `http://localhost:8082` to create the admin
   account. Friends are invited from its Settings page.

An album with `nsfw` on in its Config, or inside one of `WEB_NSFW_FOLDERS`,
is visible only to accounts you allow. Before putting the site on the internet,
see [web/README.md](https://github.com/AaronCheng1996/sendmemes-web#running-it-for-real).

## Extending

[docs/extensibility.md](docs/extensibility.md) lists every way to add to the
bot without forking it (viewer plugins, sidecar files, annotation workers,
webhooks, custom commands, an HTTP media source) and the tables in the code a
new send mode, trigger or source is added to.

## Development workflow

| Task | Command |
|---|---|
| Format Go code | `make format` |
| Lint | `make linter-golangci` |
| Unit tests | `make test` |
| Regenerate mocks | `make mock` |
| Pre-commit bundle | `make pre-commit` |

## Project layout

The repository started from a Go Clean Architecture template, so the layout
keeps that structure:

```
cmd/app                 # main entry point
config                  # env-driven config
internal/app            # wiring (Run) and migration init (build tag: migrate)
internal/controller
    restapi             # Fiber HTTP router, middleware, v1 handlers, external pages proxy
    discord             # discordgo bot, scheduler, command handlers
internal/usecase        # business logic (admin, images, sync, rules, appsettings, ...)
internal/repo
    persistent          # PostgreSQL implementations
    webapi              # external APIs (pCloud)
    localfs             # local filesystem MediaSource (MEDIA_SOURCE=local)
    httpsource          # MediaSource read from a JSON index (MEDIA_SOURCE=http)
    mediasource         # the registry of source kinds
internal/entity         # domain types
migrations              # incremental SQL migrations
ocr                     # the OCR sidecar (Python, RapidOCR)
pkg/{httpserver,logger,postgres,schedulespec}
sample                  # default fallback image (embedded)
ui                      # Vue 3 admin dashboard (git submodule)
web                     # the viewing site (git submodule)
```

## Roadmap / known follow-ups

- Move the remaining in-code tunables (`albumBatchSize`, `reactMapMaxSize`,
  `downloadTimeout`, `maxSyncNotifyMessages`, `scheduleReconcileInterval`) to
  env when deployments need to differ.
- `downloadPool` skips individual download failures with only a log line, so a
  flaky fetch looks the same as an album that had fewer images. Report them the
  way oversized files are reported.
- Push scheduled-rule reconciliation on rule change instead of the ~30s poll.
- Anti-repeat `last_sent_at` is global; consider per-rule send history if
  multiple scheduled rules should not share exclusion state.
- Replace the `*` CORS allow-list with an explicit dashboard origin once a
  hosted UI URL is decided.
- Audit-log retention.

## License

MIT — see `LICENSE`.
