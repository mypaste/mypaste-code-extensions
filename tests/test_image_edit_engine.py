"""The image editor's geometry helpers, without a browser canvas.

The toolbar's new controls all reduce to pure functions in `editor.ts`: an
arrow's bend, a rectangle's corner radius, a text line's advance, and the path
that draws a rounded rectangle. Bundled exactly as the surface build does and
exercised in node, so a change in the drawing rules is checked here rather than
only visible in a screenshot.
"""

from __future__ import annotations

import json
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
PACKAGE = ROOT / "plugins" / "com.mypaste.image-edit"
ESBUILD = ROOT / "node_modules" / ".bin" / "esbuild"
NODE = shutil.which("node")

RUNNER = r"""
import assert from "node:assert/strict";
import path from "node:path";
import { pathToFileURL } from "node:url";

const dir = process.argv[2];
const {
  DEFAULT_CUSTOM_COLOR,
  EDITOR_COLORS,
  annotationCornerRadius,
  arrowControlPoint,
  newAnnotation,
  newStyle,
  textLineHeight,
  roundedRectPath,
} = await import(pathToFileURL(path.join(dir, "editor.mjs")));

const close = (actual, expected, message) => {
  assert.ok(Math.abs(actual - expected) < 1e-9, `${message}: ${actual} != ${expected}`);
};
const checks = [];

// A straight arrow is the segment it replaces: its control point is the
// midpoint, and the head therefore points along the drag.
const straight = arrowControlPoint({ x: 0, y: 0 }, { x: 100, y: 0 }, 0);
close(straight.x, 50, "straight control x");
close(straight.y, 0, "straight control y");
checks.push("curve 0 keeps the arrow straight");

// A full bend pushes the midpoint along the drag's normal by 35% of its length,
// so a left-to-right drag bows downward and the arrow reads as a parenthesis.
const bent = arrowControlPoint({ x: 0, y: 0 }, { x: 100, y: 0 }, 1);
close(bent.x, 50, "bent control x");
close(bent.y, 35, "bent control y");
const clamped = arrowControlPoint({ x: 0, y: 0 }, { x: 100, y: 0 }, 4);
close(clamped.y, 35, "bend clamps at 1");
checks.push("the bend follows the drag normal and clamps at 1");

// Corners are a share of the shorter half-side, so a 100x40 box can never
// round past 20px and a zero slider is a plain rectangle.
close(annotationCornerRadius(100, 40, 0), 0, "no corner");
close(annotationCornerRadius(100, 40, 50), 10, "half corner");
close(annotationCornerRadius(100, 40, 100), 20, "full corner");
close(annotationCornerRadius(100, 40, 300), 20, "corner clamps");
checks.push("the corner radius is a share of the shorter half-side");

// Text spacing is a line-height multiple; the default stays the pre-toolbar
// 1.3, and both ends clamp.
close(textLineHeight(undefined), 1.3, "default line height");
close(textLineHeight(130), 1.3, "130 percent");
close(textLineHeight(220), 2.2, "220 percent");
close(textLineHeight(50), 1, "short spacing clamps");
close(textLineHeight(300), 2.4, "long spacing clamps");
checks.push("text spacing is a clamped line-height multiple");

// The rounded path falls back to a plain rect at zero, and uses four arcs
// otherwise; both leave one closed path.
function recorder() {
  const calls = [];
  return {
    calls,
    beginPath() { calls.push(["beginPath"]); },
    rect(...args) { calls.push(["rect", ...args]); },
    moveTo(...args) { calls.push(["moveTo", ...args]); },
    lineTo(...args) { calls.push(["lineTo", ...args]); },
    arcTo(...args) { calls.push(["arcTo", ...args]); },
    closePath() { calls.push(["closePath"]); },
  };
}
const plain = recorder();
roundedRectPath(plain, 10, 20, 100, 40, 0);
assert.deepEqual(plain.calls[1], ["rect", 10, 20, 100, 40]);
assert.equal(plain.calls.filter(([name]) => name === "arcTo").length, 0);
const round = recorder();
roundedRectPath(round, 10, 20, 100, 40, 12);
assert.equal(round.calls.filter(([name]) => name === "arcTo").length, 4);
assert.deepEqual(round.calls.at(-1), ["closePath"]);
checks.push("roundedRectPath draws a rect or four arcs");

// The style object and annotation extras are the contract the toolbar writes.
const style = newStyle();
assert.equal(style.color, EDITOR_COLORS[0]);
assert.equal(style.size, 4);
assert.equal(style.curve, 0);
assert.equal(style.radius, 0);
assert.equal(style.spacing, 130);
assert.equal(style.shadow, false);
assert.equal(DEFAULT_CUSTOM_COLOR, EDITOR_COLORS[0]);
checks.push("newStyle starts from the six-colour palette and neutral extras");

const point = { x: 4, y: 5 };
const annotation = newAnnotation("arrow", "#123456", 6, [point], {
  curve: 0.5,
  radius: 40,
  spacing: 150,
  shadow: true,
});
assert.equal(annotation.curve, 0.5);
assert.equal(annotation.radius, 40);
assert.equal(annotation.spacing, 150);
assert.equal(annotation.shadow, true);
point.x = 99;
assert.equal(annotation.points[0].x, 4);
const second = newAnnotation("pen", "#123456", 6, []);
assert.ok(second.id > annotation.id);
checks.push("annotations copy their points and keep the style extras");

console.log(JSON.stringify(checks));
"""


class ImageEditEngineTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls) -> None:
        if NODE is None or not ESBUILD.exists():
            raise unittest.SkipTest("node and esbuild are needed for the engine test")
        cls.temp = tempfile.TemporaryDirectory()
        work = Path(cls.temp.name)
        built = subprocess.run(
            [
                str(ESBUILD),
                str(PACKAGE / "src" / "editor.ts"),
                "--bundle",
                "--format=esm",
                "--platform=neutral",
                "--log-level=error",
                f"--outfile={work / 'editor.mjs'}",
            ],
            capture_output=True,
            text=True,
        )
        if built.returncode != 0:
            raise AssertionError(f"esbuild failed: {built.stderr}")
        runner = work / "runner.mjs"
        runner.write_text(RUNNER, encoding="utf-8")
        cls.result = subprocess.run(
            [str(NODE), str(runner), str(work)],
            capture_output=True,
            text=True,
            timeout=30,
        )

    @classmethod
    def tearDownClass(cls) -> None:
        if hasattr(cls, "temp"):
            cls.temp.cleanup()

    def test_annotation_geometry(self) -> None:
        if self.result.returncode != 0:
            self.fail(
                "engine runner failed:\n"
                f"stdout:\n{self.result.stdout}\nstderr:\n{self.result.stderr}"
            )
        checks = json.loads(self.result.stdout.strip().splitlines()[-1])
        self.assertEqual(checks, [
            "curve 0 keeps the arrow straight",
            "the bend follows the drag normal and clamps at 1",
            "the corner radius is a share of the shorter half-side",
            "text spacing is a clamped line-height multiple",
            "roundedRectPath draws a rect or four arcs",
            "newStyle starts from the six-colour palette and neutral extras",
            "annotations copy their points and keep the style extras",
        ])


if __name__ == "__main__":
    unittest.main()
