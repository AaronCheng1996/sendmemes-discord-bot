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

    def only(self, data):
        tiles = worker.prepare_image(data)
        self.assertEqual(len(tiles), 1)
        return tiles[0].image

    def test_transparency_is_flattened_onto_white(self):
        from PIL import Image

        img = Image.new("RGBA", (4, 4), (0, 0, 0, 0))
        img.putpixel((0, 0), (0, 0, 0, 255))
        arr = self.only(self.encode(img))
        self.assertEqual(arr.shape, (4, 4, 3))
        self.assertEqual(tuple(arr[3, 3]), (255, 255, 255))
        self.assertEqual(tuple(arr[0, 0]), (0, 0, 0))

    def test_channels_are_bgr(self):
        from PIL import Image

        arr = self.only(self.encode(Image.new("RGB", (2, 2), (255, 0, 0))))
        self.assertEqual(tuple(arr[0, 0]), (0, 0, 255))

    def test_large_images_are_capped(self):
        from PIL import Image

        arr = self.only(self.encode(Image.new("RGB", (3000, 2000), (255, 255, 255)), "JPEG"))
        self.assertEqual(max(arr.shape[:2]), worker.MAX_SIDE)

    def test_a_long_screenshot_is_cut_into_overlapping_tiles_at_its_own_width(self):
        from PIL import Image

        # The size of the screenshot that ran the worker out of memory.
        tiles = worker.prepare_image(self.encode(Image.new("RGB", (602, 10836), (255, 255, 255)), "JPEG"))
        self.assertGreater(len(tiles), 1)
        for t in tiles:
            self.assertTrue(t.vertical)
            self.assertEqual(t.dx, 0)
            self.assertEqual(t.image.shape[1], 602, "the width is kept, so the text stays readable")
            self.assertLessEqual(t.image.shape[0], worker.MAX_SIDE)
        self.assertEqual([t.cut_start for t in tiles], [False] + [True] * (len(tiles) - 1))
        self.assertEqual([t.cut_end for t in tiles], [True] * (len(tiles) - 1) + [False])
        self.assertEqual(tiles[0].dy, 0)
        self.assertEqual(tiles[-1].dy + tiles[-1].image.shape[0], 10836, "the last tile reaches the bottom")
        for a, b in zip(tiles, tiles[1:]):
            self.assertGreater(a.dy + a.image.shape[0], b.dy, "neighbours overlap")

    def test_a_wide_strip_is_cut_left_to_right(self):
        from PIL import Image

        tiles = worker.prepare_image(self.encode(Image.new("RGB", (6000, 400), (255, 255, 255))))
        self.assertGreater(len(tiles), 1)
        self.assertFalse(tiles[0].vertical)
        self.assertEqual({t.dy for t in tiles}, {0})
        self.assertEqual(tiles[-1].dx + tiles[-1].image.shape[1], 6000)

    def test_a_very_long_strip_is_scaled_to_fit_the_tile_limit(self):
        from PIL import Image

        saved = worker.MAX_TILES
        worker.MAX_TILES = 3
        try:
            tiles = worker.prepare_image(self.encode(Image.new("RGB", (300, 9000), (255, 255, 255))))
        finally:
            worker.MAX_TILES = saved
        self.assertLessEqual(len(tiles), 3)
        self.assertLess(tiles[0].image.shape[1], 300)

    def test_too_many_pixels_is_unreadable_before_decoding(self):
        from PIL import Image

        saved = worker.MAX_PIXELS
        worker.MAX_PIXELS = 1000
        try:
            with self.assertRaises(worker.Unreadable):
                worker.prepare_image(self.encode(Image.new("RGB", (40, 40))))
        finally:
            worker.MAX_PIXELS = saved

    def test_animated_gif_uses_the_first_frame(self):
        from PIL import Image

        frames = [Image.new("RGB", (3, 3), c) for c in ((255, 255, 255), (0, 0, 0))]
        data = self.encode(frames[0], "GIF", save_all=True, append_images=frames[1:])
        arr = self.only(data)
        self.assertEqual(tuple(arr[1, 1]), (255, 255, 255))


class Result:
    """The parts of a RapidOCR result read_tiles uses."""

    def __init__(self, boxes):
        self.boxes = [[[b.left, b.top], [b.right, b.top], [b.right, b.bottom], [b.left, b.bottom]] for b in boxes]
        self.txts = [b.text for b in boxes]
        self.scores = [b.score for b in boxes]


class TilesTest(unittest.TestCase):
    def tile(self, height, dy, cut_start, cut_end):
        import numpy as np

        return worker.Tile(np.zeros((height, 100, 3), dtype=np.uint8), dy=dy, cut_start=cut_start, cut_end=cut_end)

    def test_place_moves_boxes_and_drops_the_ones_a_seam_cut(self):
        t = self.tile(1000, 500, cut_start=True, cut_end=True)
        kept = worker.place(t, [box("頂", 0, 0, 50, 30), box("中", 0, 400, 50, 440), box("底", 0, 980, 50, 1000)])
        self.assertEqual([(b.text, b.top, b.bottom) for b in kept], [("中", 900, 940)])

    def test_picture_edges_are_not_seams(self):
        t = self.tile(1000, 0, cut_start=False, cut_end=False)
        self.assertEqual(len(worker.place(t, [box("頂", 0, 0, 50, 30), box("底", 0, 980, 50, 1000)])), 2)

    def test_dedupe_keeps_one_reading_of_a_line_in_the_overlap(self):
        boxes = [box("重複", 0, 100, 80, 130, 0.8), box("重複", 1, 101, 80, 131, 0.9), box("重複", 0, 600, 80, 630)]
        kept = worker.dedupe(boxes)
        self.assertEqual(len(kept), 2, "the same words further down are another line")
        self.assertIn(0.9, [b.score for b in kept])

    def test_read_tiles_joins_the_tiles_in_reading_order(self):
        tiles = [self.tile(1280, 0, False, True), self.tile(1280, 960, True, False)]
        answers = iter([
            Result([box("第一行", 0, 1000, 90, 1040), box("半", 0, 1250, 90, 1280)]),
            Result([box("第一行", 0, 40, 90, 80), box("半行", 0, 290, 90, 330), box("最後", 0, 1200, 90, 1240)]),
        ])
        text = worker.read_tiles(lambda image: next(answers), tiles, 0.5)
        self.assertEqual(text, "第一行\n半行\n最後")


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


class InflightTest(unittest.TestCase):
    def setUp(self):
        import tempfile

        self.path = tempfile.mktemp(prefix="ocr-reading-")
        self.inflight = worker.Inflight(self.path)

    def tearDown(self):
        self.inflight.clear()

    def test_the_picture_is_noted_while_it_is_read_and_cleared_after(self):
        seen = []

        def read(data):
            seen.append(self.inflight.left_over())
            return ""

        bot = FakeBot([{"image_id": 4}, {"image_id": 5}], fail_media=[5])
        worker.run_batch(bot, read, lambda t: "", "test-engine", 10, threading.Event(), self.inflight)
        self.assertEqual(seen, [4])
        self.assertIsNone(self.inflight.left_over(), "cleared after success and after failure")

    def test_a_picture_that_killed_the_worker_is_recorded_as_failed(self):
        self.inflight.mark(4765)
        bot = FakeBot([])
        worker.recover(bot, self.inflight, "test-engine")
        self.assertEqual(bot.puts[4765]["status"], "failed")
        self.assertIn("killed", bot.puts[4765]["error"])
        self.assertIsNone(self.inflight.left_over())

    def test_the_note_is_kept_while_the_bot_is_down(self):
        self.inflight.mark(9)
        bot = FakeBot([])

        def put(image_id, result):
            raise worker.BotUnavailable("gone")

        bot.put = put
        with self.assertRaises(worker.BotUnavailable):
            worker.recover(bot, self.inflight, "test-engine")
        self.assertEqual(self.inflight.left_over(), 9)

    def test_nothing_left_over_does_nothing(self):
        bot = FakeBot([])
        worker.recover(bot, self.inflight, "test-engine")
        self.assertEqual(bot.puts, {})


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
