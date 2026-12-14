"""sendmemes OCR sidecar.

Reads the text in the library's pictures so the bot can search them. It is an
ingest client of the bot, like the backup sidecar: it asks the bot which
images still need reading, downloads each one through the bot, runs RapidOCR
on it and sends the text back. The bot owns the data and does the searching;
this process holds no state of its own and can be restarted at any time.

Every batch that had work is reported to the bot's run log (source
"image_text"), so a broken worker shows on the dashboard's Logs page. A pass
that finds nothing to do writes nothing.
"""

from __future__ import annotations

import io
import json
import logging
import os
import re
import signal
import sys
import threading
import time
import urllib.error
import urllib.request
from dataclasses import dataclass
from datetime import datetime, timezone
from typing import Any, Callable, Sequence

# onnxruntime uploads usage telemetry to Microsoft unless told not to. This
# process promises that nothing leaves the host, so it is off before
# onnxruntime is first imported (the Dockerfile sets it too).
os.environ.setdefault("ORT_DISABLE_TELEMETRY", "1")

log = logging.getLogger("ocr")

SOURCE = "image_text"

# The longest side an image is read at. On 44 real memes, 1280 read the same
# text as 2000 in all but a few stray characters, at well under half the time:
# the detector's cost grows with the pixel count.
MAX_SIDE = 1280

# A picture longer than this many times its width (or wider than this many
# times its height) is read in tiles. Shrinking a 602 x 10836 screenshot to
# 1280 on its long side leaves a strip 71 px wide whose text nobody can read,
# and the detector then scales that strip's short side back up to 736 px: a
# 736 x 13000 pass that ran the worker out of memory on every try.
MAX_ASPECT = 3.0

# Neighbouring tiles share this share of their length, so a line cut at one
# tile's edge is whole in the next.
TILE_OVERLAP = 0.25

# Past this many tiles the whole strip is scaled down to fit, bounding the
# time one picture can take.
MAX_TILES = 24

# A box this close to a seam was cut by it; the neighbouring tile has the
# line whole.
SEAM_MARGIN = 2

# A picture with more pixels than this is not decoded at all: decoding alone
# would take most of the container's memory.
MAX_PIXELS = 50_000_000

# A file larger than this is not worth downloading to look for a caption.
MAX_BYTES = 30 * 1024 * 1024

# The picture being read is noted in this file first. When the kernel kills
# the worker part way through one (out of memory), the note survives the
# container's restart and that picture is recorded as failed, instead of being
# handed out first again on every start and killing the worker each time.
INFLIGHT_FILE = "/tmp/ocr-reading"

# This many pictures in a row failing for a reason other than the file itself
# (the media source or the OCR engine) stops the batch: something is down, and
# going on would only use up every picture's retries.
FAILURE_STREAK_LIMIT = 3


class Unreadable(Exception):
    """This one file cannot be read: gone, too large, or not an image.

    It is recorded as failed and says nothing about the worker or the media
    source, so it never fails the run.
    """


class SourceFailed(Exception):
    """The bot's media source could not deliver this file."""

# The model setups the image ships with, as (PP-OCR version, model size).
# v6-small read real memes best; v5-mobile is about twice as fast and drops
# the odd character. Both are baked into the image, so switching is only an
# environment change.
MODELS = {
    "v6-small": ("PP-OCRv6", "small"),
    "v5-mobile": ("PP-OCRv5", "mobile"),
}


# --- configuration -----------------------------------------------------------


def parse_duration(value: str) -> float:
    """Parse "300", "300s", "5m" or "1h" into seconds."""
    m = re.fullmatch(r"\s*(\d+(?:\.\d+)?)\s*([smh]?)\s*", value or "")
    if not m:
        raise ValueError(f"invalid duration: {value!r}")
    n = float(m.group(1))
    return n * {"": 1, "s": 1, "m": 60, "h": 3600}[m.group(2)]


@dataclass(frozen=True)
class Config:
    bot_url: str
    ingest_key: str
    interval: float
    batch: int
    min_score: float
    threads: int
    model: str

    @staticmethod
    def from_env(env: dict[str, str] | None = None) -> "Config":
        env = dict(os.environ if env is None else env)
        key = env.get("OCR_INGEST_KEY", "").strip()
        if not key:
            raise SystemExit("OCR_INGEST_KEY is not set: the bot would refuse every request")
        return Config(
            bot_url=env.get("OCR_BOT_URL", "http://sendmemes-discord-bot:8080").rstrip("/"),
            ingest_key=key,
            interval=parse_duration(env.get("OCR_INTERVAL", "5m")),
            batch=max(1, int(env.get("OCR_BATCH", "100"))),
            min_score=float(env.get("OCR_MIN_SCORE", "0.5")),
            threads=max(1, int(env.get("OCR_THREADS", "1"))),
            model=_model(env.get("OCR_MODEL", "")),
        )


def _model(value: str) -> str:
    name = value.strip().lower() or "v6-small"
    if name not in MODELS:
        raise SystemExit(f"OCR_MODEL must be one of {', '.join(MODELS)}, not {value!r}")
    return name


# --- turning OCR boxes into text ---------------------------------------------


@dataclass(frozen=True)
class Box:
    text: str
    score: float
    left: float
    top: float
    right: float
    bottom: float

    @property
    def middle(self) -> float:
        return (self.top + self.bottom) / 2

    @property
    def height(self) -> float:
        return max(1.0, self.bottom - self.top)


def make_boxes(points: Sequence[Sequence[Sequence[float]]], texts: Sequence[str], scores: Sequence[float]) -> list[Box]:
    """Turn RapidOCR's quadrilaterals into axis-aligned boxes."""
    out = []
    for quad, text, score in zip(points, texts, scores):
        xs = [p[0] for p in quad]
        ys = [p[1] for p in quad]
        out.append(Box(str(text), float(score), min(xs), min(ys), max(xs), max(ys)))
    return out


def _joiner(left: str, right: str) -> str:
    """Words in Latin script need a space between boxes; CJK text does not."""
    if left and right and left[-1].isascii() and right[0].isascii() and left[-1].isalnum() and right[0].isalnum():
        return " "
    return ""


def assemble(boxes: Sequence[Box], min_score: float) -> str:
    """Put boxes in reading order: rows top to bottom, each row left to right.

    A box joins the current row when its vertical middle falls within half a
    row height of the row's middle, which keeps a caption split into several
    boxes on one line without merging stacked lines.
    """
    kept = [b for b in boxes if b.text.strip() and b.score >= min_score]
    kept.sort(key=lambda b: (b.middle, b.left))

    rows: list[list[Box]] = []
    for box in kept:
        if rows:
            row = rows[-1]
            middle = sum(b.middle for b in row) / len(row)
            height = sum(b.height for b in row) / len(row)
            if abs(box.middle - middle) <= height / 2:
                row.append(box)
                continue
        rows.append([box])

    lines = []
    for row in rows:
        row.sort(key=lambda b: b.left)
        line = ""
        for box in row:
            text = box.text.strip()
            line += _joiner(line, text) + text
        lines.append(line)
    return "\n".join(lines)


class Hant:
    """Simplified-to-Traditional (Taiwan) conversion for search.

    Only a converted text that differs from the original is worth keeping: the
    bot searches both, and an identical copy would just double the row.
    """

    def __init__(self) -> None:
        from opencc import OpenCC

        self._cc = OpenCC("s2twp")

    def __call__(self, text: str) -> str:
        if not text:
            return ""
        converted = self._cc.convert(text)
        return "" if converted == text else converted


# --- images ------------------------------------------------------------------


@dataclass(frozen=True)
class Tile:
    """One piece of a picture, ready for the OCR engine.

    An ordinary picture is a single tile. A long one is cut along its long
    side; dx and dy place each tile in the (scaled) picture, so boxes from
    every tile land in one frame and assemble can order them.
    """

    image: Any  # BGR numpy array, what RapidOCR works in
    dx: int = 0
    dy: int = 0
    vertical: bool = True  # the tiles run top to bottom (False: left to right)
    cut_start: bool = False  # the tile's top (or left) edge is a seam
    cut_end: bool = False  # its bottom (or right) edge is a seam


def prepare_image(data: bytes) -> list[Tile]:
    """Decode an image for OCR: first frame, flattened onto white, capped size.

    Transparency is flattened onto white because a meme with black text on a
    transparent background would otherwise turn into black on black. A picture
    within MAX_ASPECT is scaled to MAX_SIDE on its long side and read whole;
    a longer one keeps a readable width and is cut into overlapping tiles.
    """
    from PIL import Image

    try:
        img = Image.open(io.BytesIO(data))
        if img.width * img.height > MAX_PIXELS:
            raise Unreadable(f"{img.width} x {img.height} is more pixels than this reader decodes")
        img.seek(0)  # animated GIF/WebP: the first frame carries the caption often enough
        if img.mode in ("RGBA", "LA") or (img.mode == "P" and "transparency" in img.info):
            rgba = img.convert("RGBA")
            canvas = Image.new("RGB", rgba.size, (255, 255, 255))
            canvas.paste(rgba, mask=rgba.getchannel("A"))
            img = canvas
        else:
            img = img.convert("RGB")
    except (OSError, ValueError, Image.DecompressionBombError) as err:
        raise Unreadable(f"not a readable image: {err}") from err

    short, long = sorted(img.size)
    if long <= MAX_ASPECT * short:
        if long > MAX_SIDE:
            img.thumbnail((MAX_SIDE, MAX_SIDE))
        return [Tile(_bgr(img))]
    return _tiles(img)


def _tiles(img: Any) -> list[Tile]:
    """Cut a long picture into overlapping tiles of at most MAX_SIDE a side."""
    from PIL import Image

    vertical = img.height > img.width
    short, long = (img.width, img.height) if vertical else (img.height, img.width)

    size = MAX_SIDE
    step = int(size * (1 - TILE_OVERLAP))
    scale = min(1.0, size / short)
    # Past MAX_TILES, shrink further so the strip fits in that many.
    scale = min(scale, ((MAX_TILES - 1) * step + size) / long)
    if scale < 1.0:
        new = (round(img.width * scale), round(img.height * scale))
        img = img.resize((max(1, new[0]), max(1, new[1])), Image.Resampling.LANCZOS)
        long = img.height if vertical else img.width

    starts = list(range(0, max(1, long - size), step))
    if not starts or starts[-1] + size < long:
        starts.append(max(0, long - size))

    tiles = []
    for i, start in enumerate(starts):
        end = min(long, start + size)
        crop = img.crop((0, start, img.width, end) if vertical else (start, 0, end, img.height))
        tiles.append(Tile(
            _bgr(crop),
            dx=0 if vertical else start,
            dy=start if vertical else 0,
            vertical=vertical,
            cut_start=i > 0,
            cut_end=i < len(starts) - 1,
        ))
    return tiles


def _bgr(img: Any) -> Any:
    import numpy as np

    return np.ascontiguousarray(np.asarray(img)[:, :, ::-1])


def place(tile: Tile, boxes: Sequence[Box]) -> list[Box]:
    """Move a tile's boxes into the picture's frame, dropping the ones a seam cut."""
    length = tile.image.shape[0] if tile.vertical else tile.image.shape[1]
    out = []
    for b in boxes:
        start, end = (b.top, b.bottom) if tile.vertical else (b.left, b.right)
        if (tile.cut_start and start <= SEAM_MARGIN) or (tile.cut_end and end >= length - SEAM_MARGIN):
            continue
        out.append(Box(b.text, b.score, b.left + tile.dx, b.top + tile.dy, b.right + tile.dx, b.bottom + tile.dy))
    return out


def dedupe(boxes: Sequence[Box]) -> list[Box]:
    """Keep one reading of a line that two overlapping tiles both read."""
    kept: list[Box] = []
    for b in sorted(boxes, key=lambda b: -b.score):
        if not any(k.text.strip() == b.text.strip() and _overlap(k, b) > 0.5 for k in kept):
            kept.append(b)
    return kept


def _overlap(a: Box, b: Box) -> float:
    """How much of the smaller box the two share, 0 to 1."""
    w = min(a.right, b.right) - max(a.left, b.left)
    h = min(a.bottom, b.bottom) - max(a.top, b.top)
    if w <= 0 or h <= 0:
        return 0.0
    smaller = min((a.right - a.left) * (a.bottom - a.top), (b.right - b.left) * (b.bottom - b.top))
    return (w * h) / smaller if smaller > 0 else 0.0


def read_tiles(ocr: Callable[[Any], Any], tiles: Sequence[Tile], min_score: float) -> str:
    """Run the engine on every tile and assemble the text of the whole picture."""
    boxes: list[Box] = []
    for tile in tiles:
        result = ocr(tile.image)
        if result is None or result.boxes is None or result.txts is None:
            continue
        boxes += place(tile, make_boxes(result.boxes, result.txts, result.scores))
    if len(tiles) > 1:
        boxes = dedupe(boxes)
    return assemble(boxes, min_score)


class Reader:
    """RapidOCR, configured once."""

    def __init__(self, cfg: Config) -> None:
        self.engine_name = engine_name(cfg.model)
        self._ocr = new_engine(cfg.model, cfg.threads)
        self._min_score = cfg.min_score

    def read(self, tiles: Sequence[Tile]) -> str:
        return read_tiles(self._ocr, tiles, self._min_score)


def engine_name(model: str) -> str:
    """The name stored with each result, e.g. "rapidocr-ppocrv6-small"."""
    version, size = MODELS[model]
    return f"rapidocr-{version.lower().replace('-', '')}-{size}"


def new_engine(model: str, threads: int) -> Any:
    """Build RapidOCR for one of MODELS. The Dockerfile calls this to bake the models in."""
    from rapidocr import LangRec, ModelType, OCRVersion, RapidOCR

    version, size = MODELS[model]
    return RapidOCR(
        params={
            # "warning" logs every picture without text.
            "Global.log_level": "error",
            "Global.text_score": 0.0,  # filtered in assemble, so one threshold rules
            "Det.ocr_version": OCRVersion(version),
            "Det.model_type": ModelType(size),
            "Rec.ocr_version": OCRVersion(version),
            "Rec.model_type": ModelType(size),
            # "ch" reads Chinese in both scripts plus English and kana.
            "Rec.lang_type": LangRec("ch"),
            "EngineConfig.onnxruntime.intra_op_num_threads": threads,
            "EngineConfig.onnxruntime.inter_op_num_threads": 1,
        }
    )



def self_test() -> None:
    """Read a rendered line with every model setup, or exit non-zero.

    The Dockerfile runs this. RapidOCR fetches a model on the first read that
    needs it, so this is what bakes them all into the image, and an image
    whose OCR cannot read fails its build instead of shipping.
    """
    from PIL import Image, ImageDraw, ImageFont

    def line_at(height: int, y: int) -> bytes:
        img = Image.new("RGB", (720, height), "white")
        ImageDraw.Draw(img).text((24, y), "SEND MEMES 2026", fill="black", font=ImageFont.load_default(size=52))
        buf = io.BytesIO()
        img.save(buf, "PNG")
        return buf.getvalue()

    short = prepare_image(line_at(120, 30))
    # A long screenshot, read in tiles, with the line across the first seam:
    # the first tile's half of it is dropped and the second tile reads it whole.
    tall = prepare_image(line_at(6000, int(MAX_SIDE) - 30))
    if len(tall) < 2:
        raise SystemExit("self-test: a 720 x 6000 picture was not cut into tiles")
    for model in MODELS:
        ocr = new_engine(model, 1)
        text = read_tiles(ocr, short, 0.5)
        if "2026" not in text:
            raise SystemExit(f"self-test: {model} read {text!r} instead of the test line")
        print(f"self-test: {model} read {text!r}")
        text = read_tiles(ocr, tall, 0.5)
        if text.count("2026") != 1:
            raise SystemExit(f"self-test: {model} read {text!r} from the tiled picture instead of the test line once")
        print(f"self-test: {model} read {text!r} from {len(tall)} tiles")

# --- talking to the bot --------------------------------------------------------


class BotUnavailable(Exception):
    """The bot could not be reached or refused us; the batch stops."""


class Bot:
    def __init__(self, cfg: Config) -> None:
        self._base = cfg.bot_url
        self._key = cfg.ingest_key

    def _request(self, method: str, path: str, body: Any = None, timeout: float = 30) -> bytes:
        data = None if body is None else json.dumps(body, ensure_ascii=False).encode("utf-8")
        req = urllib.request.Request(self._base + path, data=data, method=method)
        req.add_header("X-Ingest-Key", self._key)
        if data is not None:
            req.add_header("Content-Type", "application/json; charset=utf-8")
        try:
            with urllib.request.urlopen(req, timeout=timeout) as resp:
                return resp.read(MAX_BYTES + 1)
        except urllib.error.HTTPError as err:
            # 502 is the bot reporting that its media source failed for one
            # file (see media); every other 5xx means the bot itself is in
            # trouble.
            if err.code in (401, 403) or (err.code >= 500 and err.code != 502):
                raise BotUnavailable(f"{method} {path}: HTTP {err.code}") from err
            raise
        except (urllib.error.URLError, TimeoutError, ConnectionError) as err:
            raise BotUnavailable(f"{method} {path}: {err}") from err

    def pending(self, limit: int) -> tuple[list[dict[str, Any]], int]:
        raw = json.loads(self._request("GET", f"/v1/image-text/pending?limit={limit}"))
        return list(raw.get("items") or []), int(raw.get("remaining") or 0)

    def media(self, image_id: int) -> bytes:
        try:
            data = self._request("GET", f"/v1/image-text/media/{image_id}", timeout=120)
        except urllib.error.HTTPError as err:
            if err.code == 502:
                raise SourceFailed("the media source could not deliver it (HTTP 502)") from err
            raise Unreadable(f"the bot would not serve it (HTTP {err.code})") from err
        if len(data) > MAX_BYTES:
            raise Unreadable(f"larger than {MAX_BYTES // (1024 * 1024)} MB")
        return data

    def put(self, image_id: int, result: dict[str, Any]) -> None:
        self._request("PUT", f"/v1/image-text/{image_id}", result)

    def open_run(self, summary: str) -> int | None:
        try:
            raw = self._request(
                "POST", "/v1/runs",
                {"source": SOURCE, "task": "read text", "status": "running", "summary": summary},
            )
            return int(json.loads(raw)["id"])
        except Exception as err:  # the log is a courtesy; never let it stop the work
            log.warning("run not reported: %s", err)
            return None

    def close_run(self, run_id: int | None, status: str, summary: str, detail: dict[str, Any], error: str = "") -> None:
        if run_id is None:
            return
        try:
            self._request(
                "PATCH", f"/v1/runs/{run_id}",
                {"status": status, "summary": summary, "detail": detail, "error": error,
                 "finished_at": datetime.now(timezone.utc).isoformat()},
            )
        except Exception as err:
            log.warning("run %s not closed: %s", run_id, err)


# --- the work ------------------------------------------------------------------


class Inflight:
    """The note of which picture is being read; see INFLIGHT_FILE."""

    def __init__(self, path: str | None) -> None:
        self._path = path

    def mark(self, image_id: int) -> None:
        if not self._path:
            return
        try:
            with open(self._path, "w", encoding="ascii") as f:
                f.write(str(image_id))
        except OSError as err:
            log.warning("image %d: could not note it as being read: %s", image_id, err)

    def clear(self) -> None:
        if not self._path:
            return
        try:
            os.remove(self._path)
        except FileNotFoundError:
            pass
        except OSError as err:
            log.warning("could not clear %s: %s", self._path, err)

    def left_over(self) -> int | None:
        """The picture a killed worker was reading, if there was one."""
        if not self._path:
            return None
        try:
            with open(self._path, encoding="ascii") as f:
                return int(f.read().strip())
        except FileNotFoundError:
            return None
        except (OSError, ValueError):
            self.clear()
            return None


def recover(bot: Bot, inflight: Inflight, engine: str) -> None:
    """Record the picture a killed worker was reading as failed.

    It then takes its turn like any failed picture and is given up on once
    its retries run out, rather than killing every worker that starts.
    """
    image_id = inflight.left_over()
    if image_id is None:
        return
    log.warning("image %d: the worker was killed while reading it; recording it as failed", image_id)
    try:
        bot.put(image_id, {
            "status": "failed", "engine": engine,
            "error": "the reader was killed while reading it, most likely for running out of memory",
        })
    except BotUnavailable:
        raise  # keep the note and try again on the next pass
    except Exception as err:
        log.warning("image %d: result not stored: %s", image_id, err)
    inflight.clear()


@dataclass
class Tally:
    read: int = 0
    with_text: int = 0
    failed: int = 0
    seconds: float = 0.0

    def summary(self) -> str:
        parts = [f"Read {self.read} image(s), {self.with_text} with text"]
        if self.failed:
            parts.append(f"{self.failed} failed")
        return ", ".join(parts)


def run_batch(
    bot: Bot,
    read: Callable[[bytes], str],
    hant: Callable[[str], str],
    engine: str,
    batch: int,
    stop: threading.Event,
    inflight: Inflight | None = None,
) -> Tally | None:
    """Read one batch. Returns None when there was nothing to do."""
    inflight = inflight or Inflight(None)
    items, remaining = bot.pending(batch)
    if not items:
        return None

    run_id = bot.open_run(f"Reading {len(items)} image(s), {remaining} waiting in all")
    tally = Tally()
    started = time.monotonic()
    error = ""
    streak = 0
    try:
        for item in items:
            if stop.is_set():
                break
            image_id = int(item["image_id"])
            # Cleared however the picture ends, short of the process being
            # killed, which is exactly the case the note is for.
            inflight.mark(image_id)
            try:
                text = read(bot.media(image_id))
                bot.put(image_id, {"status": "done", "text": text, "text_hant": hant(text), "engine": engine})
                tally.read += 1
                tally.with_text += bool(text)
                streak = 0
            except BotUnavailable:
                raise
            except Exception as err:  # one bad file must not sink the batch
                # Recorded even when the source is to blame, so a file it can
                # never deliver uses up its retries instead of blocking the
                # queue for good.
                tally.failed += 1
                log.warning("image %d: %s", image_id, err)
                try:
                    bot.put(image_id, {"status": "failed", "engine": engine, "error": str(err)[:500]})
                except BotUnavailable:
                    raise
                except Exception as put_err:
                    log.warning("image %d: result not stored: %s", image_id, put_err)
                if not isinstance(err, Unreadable):
                    streak += 1
                    if streak >= FAILURE_STREAK_LIMIT:
                        error = f"{streak} pictures in a row failed, stopping until the next pass: {err}"
                        log.warning("%s", error)
                        break
            finally:
                inflight.clear()
    except BotUnavailable as err:
        error = str(err)
        raise
    finally:
        tally.seconds = round(time.monotonic() - started, 1)
        detail = {
            "read": tally.read, "with_text": tally.with_text, "failed": tally.failed,
            "remaining_before": remaining, "seconds": tally.seconds, "engine": engine,
        }
        # Files that failed are recorded and retried, so a batch with some
        # still succeeded. Only losing the bot, or a streak that points at the
        # media source or the engine, is a failed run worth an alert.
        status = "failed" if error else "succeeded"
        bot.close_run(run_id, status, tally.summary(), detail, error)
    log.info("%s in %.0fs", tally.summary(), tally.seconds)
    return tally


def main() -> None:
    logging.basicConfig(
        level=os.environ.get("OCR_LOG_LEVEL", "INFO").upper(),
        format="%(asctime)s %(levelname)s %(name)s: %(message)s",
        stream=sys.stdout,
    )
    cfg = Config.from_env()
    stop = threading.Event()
    for sig in (signal.SIGTERM, signal.SIGINT):
        signal.signal(sig, lambda *_: stop.set())

    reader = Reader(cfg)
    hant = Hant()
    bot = Bot(cfg)
    log.info("reading text for %s every %ss, %d per batch, engine %s", cfg.bot_url, int(cfg.interval), cfg.batch, reader.engine_name)

    def read(data: bytes) -> str:
        return reader.read(prepare_image(data))

    inflight = Inflight(INFLIGHT_FILE)
    while not stop.is_set():
        try:
            recover(bot, inflight, reader.engine_name)
            tally = run_batch(bot, read, hant, reader.engine_name, cfg.batch, stop, inflight)
        except BotUnavailable as err:
            log.warning("bot unavailable, waiting for the next pass: %s", err)
            tally = None
        except Exception:
            log.exception("pass failed")
            tally = None
        # A full batch that got somewhere means a backlog: go straight on to
        # the next one. One where nothing could be read waits, so a file the
        # bot keeps handing back cannot spin the loop.
        if tally is not None and tally.read and tally.read + tally.failed >= cfg.batch:
            continue
        stop.wait(cfg.interval)


if __name__ == "__main__":
    main()
