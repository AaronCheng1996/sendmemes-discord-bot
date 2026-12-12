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

# A file larger than this is not worth downloading to look for a caption.
MAX_BYTES = 30 * 1024 * 1024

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


def prepare_image(data: bytes) -> Any:
    """Decode an image for OCR: first frame, flattened onto white, capped size.

    Transparency is flattened onto white because a meme with black text on a
    transparent background would otherwise turn into black on black.
    Returns a BGR numpy array, which is what RapidOCR works in.
    """
    import numpy as np
    from PIL import Image

    try:
        img = Image.open(io.BytesIO(data))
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
    if max(img.size) > MAX_SIDE:
        img.thumbnail((MAX_SIDE, MAX_SIDE))
    rgb = np.asarray(img)
    return np.ascontiguousarray(rgb[:, :, ::-1])


class Reader:
    """RapidOCR, configured once."""

    def __init__(self, cfg: Config) -> None:
        self.engine_name = engine_name(cfg.model)
        self._ocr = new_engine(cfg.model, cfg.threads)
        self._min_score = cfg.min_score

    def read(self, image: Any) -> str:
        result = self._ocr(image)
        if result is None or result.boxes is None or result.txts is None:
            return ""
        return assemble(make_boxes(result.boxes, result.txts, result.scores), self._min_score)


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

    img = Image.new("RGB", (720, 120), "white")
    ImageDraw.Draw(img).text((24, 30), "SEND MEMES 2026", fill="black", font=ImageFont.load_default(size=52))
    buf = io.BytesIO()
    img.save(buf, "PNG")
    image = prepare_image(buf.getvalue())
    for model in MODELS:
        result = new_engine(model, 1)(image)
        text = "" if result is None or result.boxes is None else assemble(make_boxes(result.boxes, result.txts, result.scores), 0.5)
        if "2026" not in text:
            raise SystemExit(f"self-test: {model} read {text!r} instead of the test line")
        print(f"self-test: {model} read {text!r}")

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
) -> Tally | None:
    """Read one batch. Returns None when there was nothing to do."""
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

    while not stop.is_set():
        try:
            tally = run_batch(bot, read, hant, reader.engine_name, cfg.batch, stop)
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
