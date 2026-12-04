"""The translation package: its manifest and its pure reading helpers.

The page's helpers (`src/text.ts`) are bundled with the same esbuild the surface
build uses and run under Node. The fixtures are short texts: no request is
made, no entry is read. The Go runtime has its own `go test` suite in
`src/internal/...`; this file covers the boundaries the page owns.

The manifest half pins the trust story: the page reads the entry through the
host, sends only paragraphs to translate.googleapis.com through the host's
`network.outbound` proxy, and keeps the one reading preference in the
package's private storage. It never asks for `surface.network`, which is
reserved for pinned official pages (D-1089 / D-1095).
"""

from __future__ import annotations

import json
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
PACKAGE = ROOT / "plugins" / "com.mypaste.translate"
ESBUILD = ROOT / "node_modules" / ".bin" / "esbuild"
NODE = shutil.which("node")
MAX_DOCUMENT_BYTES = 1 << 20

RUNNER = r"""
import assert from "node:assert/strict";
import path from "node:path";
import { pathToFileURL } from "node:url";

const work = process.argv[2];
const {
  TARGETS, WORD_WRAP_LIMIT, isTarget, lookupable, splitBlocks,
  tokenize, tokenizeFallback, parseParagraph, parseWord, parseSettingsAnswer,
  partLabel, cardText,
} = await import(pathToFileURL(path.join(work, "text.mjs")).href);

// -- paragraphs keep the entry's own rhythm --------------------------------
assert.deepEqual(splitBlocks("第一段\n\n第二段"), [{ text: "第一段" }, { text: "第二段" }]);
assert.deepEqual(
  splitBlocks("一行一段\n二行一段\n三行一段"),
  [{ text: "一行一段" }, { text: "二行一段" }, { text: "三行一段" }],
);
assert.deepEqual(splitBlocks("  \n\n  "), []);
assert.deepEqual(splitBlocks("  缩进的段落  \r\n\r\n下一段"), [
  { text: "缩进的段落" }, { text: "下一段" },
]);

// -- words: every byte is kept, words become clickable ---------------------
const sample = "Hello, 世界! It's fine.";
const spans = tokenize(sample);
assert.equal(spans.map((span) => span.text).join(""), sample);
assert.ok(spans.some((span) => span.word && span.text === "Hello"));
assert.ok(spans.every((span) => !span.word || span.text.trim() !== ""));

const fallback = tokenizeFallback("Hello 世界");
assert.equal(fallback.map((span) => span.text).join(""), "Hello 世界");
assert.deepEqual(
  fallback.filter((span) => span.word).map((span) => span.text),
  ["Hello", "世", "界"],
);

assert.equal(lookupable("Hello"), true);
assert.equal(lookupable("don't"), true);
assert.equal(lookupable("123"), false);
assert.equal(lookupable(""), false);
assert.equal(lookupable("a".repeat(49)), false);

// -- the runtime's answers are validated, never trusted --------------------
const paragraph = parseParagraph(JSON.stringify({
  translation: "你好", source: "en", target: "zh-CN",
}));
assert.equal(paragraph.translation, "你好");
assert.equal(paragraph.source, "en");
assert.equal(paragraph.target, "zh-CN");
assert.equal(parseParagraph("not json"), null);
assert.equal(parseParagraph(""), null);
assert.equal(parseParagraph(undefined), null);
assert.equal(parseParagraph(JSON.stringify({ source: "en" })), null);

const word = parseWord(JSON.stringify({
  source: "en",
  target: "zh-CN",
  word: {
    term: "run",
    phonetics: [{ label: "", value: "rən" }],
    translation: "跑",
    entries: [{
      part: "verb",
      terms: ["跑", "运行"],
      senses: [{ word: "跑动", reverse: ["move fast"] }],
    }],
  },
}));
assert.equal(word.term, "run");
assert.deepEqual(word.phonetics, [{ label: "", value: "rən" }]);
assert.equal(word.entries[0].part, "verb");
assert.deepEqual(word.entries[0].terms, ["跑", "运行"]);
assert.deepEqual(word.entries[0].senses[0].reverse, ["move fast"]);
assert.equal(parseWord(JSON.stringify({ word: { term: "run" } })).entries.length, 0);
assert.equal(
  parseWord(JSON.stringify({
    word: { term: "run", phonetics: [{ label: "US", value: "  " }] },
  })).phonetics.length,
  0,
);
assert.equal(parseWord("{}"), null);

const settingsAnswer = parseSettingsAnswer(JSON.stringify({
  settings: { provider: "google", target: "en", model: "" },
  providers: [{ id: "google", name: "Google", targets: ["en", "zh-CN"] }],
}));
assert.equal(settingsAnswer.settings.target, "en");
assert.equal(settingsAnswer.settings.provider, "google");
assert.equal(settingsAnswer.providers[0].id, "google");
assert.equal(
  parseSettingsAnswer(JSON.stringify({
    settings: { provider: "google", target: "zh_CN" },
    providers: [],
  })),
  null,
);
assert.equal(parseSettingsAnswer(""), null);

assert.equal(isTarget("zh-CN"), true);
assert.equal(isTarget("auto"), true);
assert.equal(isTarget("zh_CN"), false);
assert.equal(isTarget("e"), false);
assert.ok(TARGETS.some((entry) => entry.code === "auto"));
assert.ok(TARGETS.some((entry) => entry.code === "zh-CN"));
assert.ok(WORD_WRAP_LIMIT >= 2000);

// -- the card speaks the reader's language ---------------------------------
assert.equal(partLabel("verb"), "动词");
assert.equal(partLabel("NOUN"), "名词");
assert.equal(partLabel("gerund"), "gerund");
assert.equal(
  cardText(word),
  "run\n/rən/\n跑\n动词  跑 · 运行",
);

process.stdout.write("translate helpers: ok\n");
"""


class TranslateManifestTests(unittest.TestCase):
    def setUp(self) -> None:
        self.manifest = json.loads(
            (PACKAGE / "mypaste.plugin.json").read_text(encoding="utf-8"))

    def test_the_page_opens_a_text_entry(self) -> None:
        manifest = self.manifest
        self.assertEqual(manifest["manifestVersion"], 3)
        self.assertEqual(manifest["kind"], "ui")
        self.assertEqual(manifest["id"], "com.mypaste.translate")
        surface = manifest["surface"]
        self.assertEqual(surface["entry"], "preview.html")
        self.assertEqual(surface["forms"], ["text"])
        self.assertEqual(surface["role"], "open")
        self.assertEqual(surface["chrome"], "page")

    def test_the_declared_endpoints_are_the_services_offered(self) -> None:
        runtime = self.manifest["runtime"]
        self.assertEqual(runtime["mode"], "command")
        self.assertEqual(runtime["protocolVersion"], 2)
        self.assertEqual(runtime["entrypoint"], "translate")
        self.assertEqual(runtime["networkHosts"], [
            "translate.googleapis.com",
            "api.mymemory.translated.net",
            "dict.youdao.com",
            "index-translate.bilibili.com",
            "api.deepseek.com",
        ])
        # The reader types these two hosts, so they ride in configuredHosts
        # instead of a fixed list (D-1180).
        self.assertEqual(runtime["configuredHosts"], ["openaiurl", "claudeurl"])
        # surface.network would need an app-side pin; outbound does not.
        self.assertNotIn("surface.network", self.manifest["capabilities"])
        self.assertNotIn("network.inspect", self.manifest["capabilities"])

    def test_capabilities_stay_inside_the_closed_list(self) -> None:
        capabilities = set(self.manifest["capabilities"])
        self.assertEqual(
            capabilities,
            {"entity.read", "network.outbound", "storage.plugin"},
        )
        for command in self.manifest["commands"]:
            self.assertEqual(command["forms"], ["text"])
            self.assertLessEqual(set(command["capabilities"]), capabilities)
            self.assertNotIn("placement", command)

    def test_commands_are_the_pages_own(self) -> None:
        ids = [command["id"] for command in self.manifest["commands"]]
        self.assertEqual(ids, [
            "translate.paragraph", "translate.word", "translate.settings",
        ])


class TranslatePageTests(unittest.TestCase):
    def test_the_built_page_is_one_self_contained_document(self) -> None:
        page = PACKAGE / "preview.html"
        self.assertTrue(page.exists(), "run scripts/build-surfaces.mjs")
        document = page.read_text(encoding="utf-8")
        self.assertLessEqual(
            len(document.encode("utf-8")), MAX_DOCUMENT_BYTES,
            "the host refuses a surface document over 1 MiB (D-1091)")
        self.assertNotIn("<!--bundle-->", document)
        self.assertNotIn("<script src=", document)
        self.assertNotIn("<link rel=\"stylesheet\"", document)
        self.assertIn("translate.paragraph", document)
        self.assertIn("translate.word", document)


@unittest.skipUnless(NODE and ESBUILD.exists(), "node and esbuild are needed")
class TranslateHelperTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls) -> None:
        cls.work = Path(tempfile.mkdtemp(prefix="translate-helpers-"))
        built = subprocess.run(
            [
                str(ESBUILD), "src/text.ts", "--bundle", "--format=esm",
                "--platform=node", f"--outfile={cls.work / 'text.mjs'}",
            ],
            cwd=PACKAGE, capture_output=True, text=True,
        )
        if built.returncode != 0:
            raise AssertionError(f"esbuild failed: {built.stderr}")
        cls.runner = cls.work / "runner.mjs"
        cls.runner.write_text(RUNNER, encoding="utf-8")

    @classmethod
    def tearDownClass(cls) -> None:
        shutil.rmtree(cls.work, ignore_errors=True)

    def test_reading_helpers(self) -> None:
        result = subprocess.run(
            [NODE, str(self.runner), str(self.work)],
            capture_output=True, text=True, timeout=60,
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("translate helpers: ok", result.stdout)


if __name__ == "__main__":
    unittest.main()
