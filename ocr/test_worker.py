"""Tests for the OCR sidecar. Run with: python -m unittest -v"""

import io
import threading
import unittest

import worker
from worker import Box, assemble, make_boxes, parse_duration


def box(text, left, top, right, bottom, score=0.9):
    return Box(text, score, left, top, right, bottom)


class ParseDurationTest(unittest.TestCase):
    def test_units(self):
        self.assertEqual(parse_duration("300"), 300)
        self.assertEqual(parse_duration("45s"), 45)
        self.assertEqual(parse_duration("5m"), 300)
        self.assertEqual(parse_duration("1h"), 3600)

    def test_rejects_nonsense(self):
        with self.assertRaises(ValueError):
            parse_duration("soon")


class AssembleTest(unittest.TestCase):
    def test_rows_read_top_to_bottom_and_left_to_right(self):
        boxes = [
            box("第二行", 10, 100, 200, 140),
            box("右邊", 220, 12, 300, 48),
            box("左邊", 10, 10, 200, 50),
        ]
        self.assertEqual(assemble(boxes, 0.5), "左邊右邊\n第二行")

    def test_latin_words_keep_a_space_and_cjk_does_not(self):
        boxes = [box("when", 0, 0, 50, 20), box("you", 60, 2, 100, 22), box("哈哈", 110, 0, 150, 20)]
        self.assertEqual(assemble(boxes, 0.5), "when you哈哈")

    def test_low_confidence_and_blank_boxes_are_dropped(self):
        boxes = [box("noise", 0, 0, 10, 10, score=0.2), box("  ", 0, 50, 10, 60), box("留下", 0, 100, 10, 110)]
        self.assertEqual(assemble(boxes, 0.5), "留下")

    def test_stacked_lines_do_not_merge(self):
        # Two lines whose boxes are close but clearly stacked.
        boxes = [box("上", 0, 0, 40, 40), box("下", 0, 42, 40, 82)]
        self.assertEqual(assemble(boxes, 0.5), "上\n下")

    def test_nothing_found(self):
        self.assertEqual(assemble([], 0.5), "")

    def test_make_boxes_from_quadrilaterals(self):
        quad = [[[10, 5], [50, 7], [49, 30], [9, 28]]]
        (b,) = make_boxes(quad, ["字"], [0.8])
        self.assertEqual((b.left, b.top, b.right, b.bottom), (9, 5, 50, 30))


class HantTest(unittest.TestCase):
    def test_converts_simplified_and_skips_traditional(self):
        hant = worker.Hant()
        self.assertEqual(hant("这是软件"), "這是軟體")
        self.assertEqual(hant("這是測試"), "")
        self.assertEqual(hant(""), "")


class PrepareImageTest(unittest.TestCase):
    def encode(self, img, fmt="PNG", **kw):
        buf = io.BytesIO()
        img.save(buf, fmt, **kw)
        return buf.getvalue()

    def test_garbage_and_truncated_files_are_unreadable(self):
        from PIL import Image

        for data in (b"definitely not an image", b"\xff\xd8\xff\xe0truncated", self.encode(Image.new("RGB", (64, 64)))[:60]):
            with self.assertRaises(worker.Unreadable):
                worker.prepare_image(data)

    def test_transparency_is_flattened_onto_white(self):
        from PIL import Image

        img = Image.new("RGBA", (4, 4), (0, 0, 0, 0))
        img.putpixel((0, 0), (0, 0, 0, 255))
        arr = worker.prepare_image(self.encode(img))
        self.assertEqual(arr.shape, (4, 4, 3))
        self.assertEqual(tuple(arr[3, 3]), (255, 255, 255))
        self.assertEqual(tuple(arr[0, 0]), (0, 0, 0))

    def test_channels_are_bgr(self):
        from PIL import Image

        arr = worker.prepare_image(self.encode(Image.new("RGB", (2, 2), (255, 0, 0))))
        self.assertEqual(tuple(arr[0, 0]), (0, 0, 255))

    def test_large_images_are_capped(self):
        from PIL import Image

        arr = worker.prepare_image(self.encode(Image.new("RGB", (800, 6000), (255, 255, 255)), "JPEG"))
        self.assertEqual(max(arr.shape[:2]), worker.MAX_SIDE)

    def test_animated_gif_uses_the_first_frame(self):
        from PIL import Image

        frames = [Image.new("RGB", (3, 3), c) for c in ((255, 255, 255), (0, 0, 0))]
        data = self.encode(frames[0], "GIF", save_all=True, append_images=frames[1:])
        arr = worker.prepare_image(data)
        self.assertEqual(tuple(arr[1, 1]), (255, 255, 255))


class FakeBot:
    def __init__(self, items, media=None, fail_media=(), source_down=()):
        self.items = items
        self.media_bytes = media or {}
        self.fail_media = set(fail_media)
        self.source_down = set(source_down)
        self.puts = {}
        self.runs = []

    def pending(self, limit):
        return self.items[:limit], len(self.items)

    def media(self, image_id):
        if image_id in self.fail_media:
            raise worker.Unreadable("cannot download")
        if image_id in self.source_down:
            raise worker.SourceFailed("source down")
        return self.media_bytes.get(image_id, b"x")

    def put(self, image_id, result):
        self.puts[image_id] = result

    def open_run(self, summary):
        self.runs.append({"summary": summary})
        return len(self.runs)

    def close_run(self, run_id, status, summary, detail, error=""):
        self.runs[run_id - 1].update(status=status, final=summary, detail=detail, error=error)


class RunBatchTest(unittest.TestCase):
    def run_batch(self, bot, read=lambda data: "文字", hant=lambda text: ""):
        return worker.run_batch(bot, read, hant, "test-engine", 10, threading.Event())

    def test_nothing_pending_writes_no_run(self):
        bot = FakeBot([])
        self.assertIsNone(self.run_batch(bot))
        self.assertEqual(bot.runs, [])

    def test_results_and_run_are_reported(self):
        bot = FakeBot([{"image_id": 1}, {"image_id": 2}])
        texts = iter(["哈哈", ""])
        tally = self.run_batch(bot, read=lambda data: next(texts))
        self.assertEqual((tally.read, tally.with_text, tally.failed), (2, 1, 0))
        self.assertEqual(bot.puts[1], {"status": "done", "text": "哈哈", "text_hant": "", "engine": "test-engine"})
        self.assertEqual(bot.puts[2]["text"], "")
        self.assertEqual(bot.runs[0]["status"], "succeeded")
        self.assertEqual(bot.runs[0]["detail"]["with_text"], 1)

    def test_a_bad_file_is_recorded_and_the_batch_goes_on(self):
        bot = FakeBot([{"image_id": 1}, {"image_id": 2}], fail_media=[1])
        tally = self.run_batch(bot)
        self.assertEqual((tally.read, tally.failed), (1, 1))
        self.assertEqual(bot.puts[1]["status"], "failed")
        self.assertIn("cannot download", bot.puts[1]["error"])
        self.assertEqual(bot.runs[0]["status"], "succeeded")

    def test_unreadable_files_never_fail_the_run(self):
        bot = FakeBot([{"image_id": i} for i in range(1, 6)], fail_media=range(1, 6))
        tally = self.run_batch(bot)
        self.assertEqual((tally.read, tally.failed), (0, 5))
        self.assertEqual(bot.runs[0]["status"], "succeeded")

    def test_a_streak_of_source_failures_stops_the_batch(self):
        bot = FakeBot([{"image_id": i} for i in range(1, 7)], source_down=range(1, 7))
        tally = self.run_batch(bot)
        # Recorded, so a file the source can never deliver uses up its retries.
        self.assertEqual(sorted(bot.puts), [1, 2, 3])
        self.assertEqual(tally.failed, 3)
        self.assertEqual(bot.runs[0]["status"], "failed")
        self.assertIn("3 pictures in a row", bot.runs[0]["error"])

    def test_a_success_resets_the_streak(self):
        bot = FakeBot([{"image_id": i} for i in range(1, 6)], source_down=[1, 2, 4, 5])
        tally = self.run_batch(bot)
        self.assertEqual((tally.read, tally.failed), (1, 4))
        self.assertEqual(bot.runs[0]["status"], "succeeded")

    def test_engine_errors_count_towards_the_streak(self):
        def broken(data):
            raise RuntimeError("onnxruntime exploded")

        bot = FakeBot([{"image_id": i} for i in range(1, 5)])
        self.run_batch(bot, read=broken)
        self.assertEqual(len(bot.puts), 3)
        self.assertEqual(bot.runs[0]["status"], "failed")

    def test_losing_the_bot_stops_the_batch_and_fails_the_run(self):
        bot = FakeBot([{"image_id": 1}, {"image_id": 2}])

        def put(image_id, result):
            raise worker.BotUnavailable("gone")

        bot.put = put
        with self.assertRaises(worker.BotUnavailable):
            self.run_batch(bot)
        self.assertEqual(bot.runs[0]["status"], "failed")
        self.assertEqual(bot.runs[0]["error"], "gone")


class ConfigTest(unittest.TestCase):
    def test_defaults(self):
        cfg = worker.Config.from_env({"OCR_INGEST_KEY": "k"})
        self.assertEqual(cfg.bot_url, "http://sendmemes-discord-bot:8080")
        self.assertEqual((cfg.interval, cfg.batch, cfg.threads, cfg.model), (300, 100, 1, "v6-small"))

    def test_model_is_checked(self):
        cfg = worker.Config.from_env({"OCR_INGEST_KEY": "k", "OCR_MODEL": " V5-Mobile "})
        self.assertEqual(cfg.model, "v5-mobile")
        with self.assertRaises(SystemExit):
            worker.Config.from_env({"OCR_INGEST_KEY": "k", "OCR_MODEL": "v4"})

    def test_engine_names(self):
        self.assertEqual(worker.engine_name("v6-small"), "rapidocr-ppocrv6-small")
        self.assertEqual(worker.engine_name("v5-mobile"), "rapidocr-ppocrv5-mobile")

    def test_key_is_required(self):
        with self.assertRaises(SystemExit):
            worker.Config.from_env({})


if __name__ == "__main__":
    unittest.main()
