"""The SQL workspace's in-page engine (protocol v3).

The SQL page has no runtime behind it: its scanner, its sqlriver-backed
formatter and its compressor are TypeScript in the package. The test bundles
those modules with the same esbuild the surface build uses and runs them under
Node, so every expectation is about what the page itself computes:

- the seven dialects keep their own identifier quoting, comments and string
  forms, an unknown picker value resolves to ANSI, and each dialect names the
  grammar profile sqlriver uses for it;
- words become keywords, types, literals, functions or names by the dialect's
  own vocabularies, and a lone `?` is a parameter while `?|` is an operator;
- beautifying follows the SQL Style Guide (keywords upper-cased, clauses
  right-aligned), honours the target line width, and is idempotent;
- a statement the grammar rejects is left exactly as written while its
  neighbours are formatted, and the finding carries a 1-based position;
- a statement the grammar does not model is counted, not reported as an error;
- compressing drops comments except optimizer hints, never rewrites a string,
  and re-inserts a space only where two units would otherwise merge.
"""

from __future__ import annotations

import json
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
PACKAGE = ROOT / "plugins" / "com.mypaste.sql"
ESBUILD = ROOT / "node_modules" / ".bin" / "esbuild"
NODE = shutil.which("node")

RUNNER = r"""
import assert from "node:assert/strict";
import path from "node:path";
import { pathToFileURL } from "node:url";

const work = process.argv[1];
const mod = await import(pathToFileURL(path.join(work, "engine.mjs")).href);
const {
  DIALECTS, DIALECT_IDS, dialectById, tokenizeSql, positionOf,
  grammarFor, scanSql, formatSql, compressSql,
} = mod;

const checks = [];

/** The tokens' text and kind, without the whitespace runs between them. */
const pairs = (sql, dialect) => tokenizeSql(sql, dialectById(dialect))
  .filter((token) => token.text.trim() !== "")
  .map((token) => [token.text, token.kind]);

const scan = (sql, dialect = "ansi") => scanSql(sql, dialectById(dialect));

const format = (sql, dialect = "ansi", width = 80) =>
  formatSql(sql, dialectById(dialect), width).text;

const compress = (sql, dialect = "ansi") =>
  compressSql(tokenizeSql(sql, dialectById(dialect)));

// The dialect picker's closed set, in display order, and the fallback; the
// three profiles sqlriver does not model keep their own colours and borrow the
// nearest grammar.
assert.deepEqual(DIALECT_IDS, [
  "ansi", "postgresql", "mysql", "sqlite", "tsql", "plsql", "bigquery",
]);
assert.deepEqual(DIALECTS.map((dialect) => dialect.label), [
  "SQL 标准", "PostgreSQL", "MySQL", "SQLite", "SQL Server",
  "Oracle PL/SQL", "BigQuery",
]);
assert.equal(dialectById("nonsense").id, "ansi");
assert.deepEqual(DIALECT_IDS.map((id) => grammarFor(id)), [
  "ansi", "postgres", "mysql", "ansi", "tsql", "ansi", "ansi",
]);
checks.push("seven dialects, one picker, and one grammar profile each");

// Words are classified by the dialect's vocabularies, not a shared word list.
assert.deepEqual(pairs("SELECT TOP 5 [my col], x FROM [dbo].[t] WHERE y = TRUE", "tsql"), [
  ["SELECT", "keyword"], ["TOP", "keyword"], ["5", "number"],
  ["[my col]", "property"], [",", ""], ["x", "property"],
  ["FROM", "keyword"], ["[dbo]", "property"], [".", ""], ["[t]", "property"],
  ["WHERE", "keyword"], ["y", "property"], ["=", ""], ["TRUE", "literal"],
]);
assert.deepEqual(pairs("SELECT `a b`, JSON_EXTRACT(j, '$.x') FROM t", "mysql"), [
  ["SELECT", "keyword"], ["`a b`", "property"], [",", ""],
  ["JSON_EXTRACT", "function"], ["(", ""], ["j", "property"],
  [",", ""], ["'$.x'", "string"], [")", ""],
  ["FROM", "keyword"], ["t", "property"],
]);
assert.deepEqual(pairs("SELECT x::int, y->>z FROM t", "postgresql"), [
  ["SELECT", "keyword"], ["x", "property"], ["::", ""], ["int", "type"],
  [",", ""], ["y", "property"], ["->>", ""], ["z", "property"],
  ["FROM", "keyword"], ["t", "property"],
]);
assert.deepEqual(pairs("SELECT :name, @row, $1 FROM t", "ansi"), [
  ["SELECT", "keyword"], [":name", "property"], [",", ""],
  ["@row", "property"], [",", ""], ["$1", "property"],
  ["FROM", "keyword"], ["t", "property"],
]);
assert.deepEqual(pairs("SELECT ?, a ?| b FROM t", "postgresql"), [
  ["SELECT", "keyword"], ["?", "property"], [",", ""],
  ["a", "property"], ["?|", ""], ["b", "property"],
  ["FROM", "keyword"], ["t", "property"],
]);
checks.push("identifier quoting and word classes follow the chosen dialect");

// Every string form stays one token, prefix included.
assert.deepEqual(pairs("SELECT E'a\\nb', $tag$hi$tag$, a ? 'k', j ?| ARRAY['a'] FROM t", "postgresql"), [
  ["SELECT", "keyword"], ["E'a\\nb'", "string"], [",", ""],
  ["$tag$hi$tag$", "string"], [",", ""], ["a", "property"], ["?", "property"],
  ["'k'", "string"], [",", ""], ["j", "property"], ["?|", ""],
  ["ARRAY", "keyword"], ["[", ""], ["'a'", "string"], ["]", ""],
  ["FROM", "keyword"], ["t", "property"],
]);
assert.deepEqual(pairs("SELECT N'x' FROM t", "mysql"), [
  ["SELECT", "keyword"], ["N'x'", "string"], ["FROM", "keyword"], ["t", "property"],
]);
assert.deepEqual(pairs("SELECT 'it''s', :name, @row, $1 FROM t", "ansi"), [
  ["SELECT", "keyword"], ["'it''s'", "string"], [",", ""],
  [":name", "property"], [",", ""], ["@row", "property"], [",", ""],
  ["$1", "property"], ["FROM", "keyword"], ["t", "property"],
]);
assert.deepEqual(pairs("SELECT a /* c */ -- d\nFROM t", "ansi"), [
  ["SELECT", "keyword"], ["a", "property"], ["/* c */", "comment"],
  ["-- d", "comment"], ["FROM", "keyword"], ["t", "property"],
]);
checks.push("strings, parameters and both comment styles keep their shape");

// The style guide: the river aligns clause keywords, identifiers keep their
// spelling, and a second pass over the output changes nothing.
assert.equal(
  format("select e.name,e.salary from employees e inner join departments d on e.department_id=d.id where e.salary>50000 order by e.salary desc;", "postgresql"),
  "SELECT e.name, e.salary\n" +
  "  FROM employees AS e\n" +
  "       INNER JOIN departments AS d\n" +
  "       ON e.department_id = d.id\n" +
  " WHERE e.salary > 50000\n" +
  " ORDER BY e.salary DESC;\n",
);
const once = format("select a,b from t where x=1 and y=2;");
assert.equal(format(once), once);
assert.equal(
  format("select first_column, second_column, third_column, fourth_column, fifth_column, sixth_column, seventh_column from t"),
  "SELECT first_column,\n" +
  "       second_column,\n" +
  "       third_column,\n" +
  "       fourth_column,\n" +
  "       fifth_column,\n" +
  "       sixth_column,\n" +
  "       seventh_column\n" +
  "  FROM t;\n",
);
assert.equal(
  format("select first_column, second_column, third_column, fourth_column, fifth_column, sixth_column, seventh_column from t", "ansi", 120),
  "SELECT first_column,\n" +
  "       second_column, third_column, fourth_column, fifth_column, sixth_column, seventh_column\n" +
  "  FROM t;\n",
);
checks.push("the style guide lays out the SQL and the target width sets the break");

// Each picker dialect reaches sqlriver with its own quoting intact.
assert.equal(format("select `a`, `b` from `t` where `a`=1 limit 10;", "mysql"),
  "SELECT `a`, `b`\n  FROM `t`\n WHERE `a` = 1\n LIMIT 10;\n");
assert.equal(format("select top 10 [a] from [dbo].[t] where [a]=N'x';", "tsql"),
  "SELECT top 10 [a]\n  FROM [dbo].[t]\n WHERE [a] = N'x';\n");
assert.equal(format("select [name] from [t] where [id]=1;", "sqlite"),
  "SELECT [name]\n  FROM [t]\n WHERE [id] = 1;\n");
assert.equal(format("select `a` from `proj.ds.t` where x=@p0;", "bigquery"),
  "SELECT `a`\n  FROM `proj.ds.t`\n WHERE x = @p0;\n");
assert.equal(format("select q'[it''s]' from dual;", "plsql"),
  "SELECT q'[it''s]'\n  FROM dual;\n");
checks.push("every picker dialect keeps its own quoting and literals");

// Findings carry 1-based positions; an unterminated literal stops the scan
// without nodes. A statement family sqlriver does not model is counted so the
// page can say "kept as written" instead of claiming an error.
assert.deepEqual(scan("select (a from t;").problems, [
  { line: 1, column: 11, length: 4, message: '此处应为 )，实际是 "from" (keyword)' },
]);
assert.deepEqual(scan("select 'abc;").problems, [
  { line: 1, column: 13, length: 1, message: "字符串字面量没有结束" },
]);
assert.equal(scan("select 'abc;").nodes, null);
const typo = scan("seelct 2;");
assert.deepEqual(typo.problems, []);
assert.equal(typo.unsupported, 1);
assert.deepEqual([scan("").problems, scan("   ").unsupported], [[], 0]);
checks.push("findings carry positions; unmodelled statements count instead");

// Recovery: what parses is formatted, what does not is left exactly as it was.
const mixed = scan("select a,b from t;\nselect (a from u;\nseelct 3;");
assert.equal(mixed.problems.length, 1);
assert.equal(mixed.problems[0].line, 2);
assert.equal(mixed.unsupported, 1);
assert.equal(
  formatSql("select a,b from t;\nselect (a from u;\nseelct 3;", dialectById("ansi"), 80).text,
  "SELECT a, b\n  FROM t;\n\nselect (a from u;\n\nseelct 3;\n",
);
assert.equal(format("select 'abc;"), "select 'abc;");
checks.push("recovery formats what parses and keeps the rest as written");

// Compressing keeps strings and hints, drops other comments, and only adds a
// space where two units would merge.
assert.deepEqual(compress("SELECT /*+ INDEX(t) */ a, 'x y' -- note\nFROM t WHERE a=1"),
  { ok: true, text: "SELECT /*+ INDEX(t) */ a, 'x y' FROM t WHERE a = 1" });
assert.deepEqual(compress("select ( a + b ) , c from t where x in (1,2)"),
  { ok: true, text: "select(a + b), c from t where x in(1, 2)" });
assert.deepEqual(compress("select -1 / 2 from t"),
  { ok: true, text: "select - 1 / 2 from t" });
assert.deepEqual(compress("  -- only\n /* c */"),
  { ok: false, message: "没有可压缩的 SQL 文本" });
checks.push("compressing removes comments and keeps lexical boundaries");

assert.deepEqual([positionOf("a\nbc", 3), positionOf("😀x", 2), positionOf("", 0)], [
  { line: 2, column: 2 }, { line: 1, column: 2 }, { line: 1, column: 1 },
]);
checks.push("positions are 1-based and counted in runes");

console.log(JSON.stringify({ ok: true, checks }));
"""


def bundle(work: Path) -> None:
    sources = ["dialect", "tokenize", "compress", "engine"]
    entry = work / "engine.ts"
    entry.write_text(
        "".join(
            f'export * from {json.dumps(str(PACKAGE / "src" / f"{name}.ts"))};\n'
            for name in sources
        ),
        encoding="utf-8",
    )
    subprocess.run(
        [
            str(ESBUILD),
            str(entry),
            "--bundle",
            "--format=esm",
            "--target=es2022",
            "--log-level=warning",
            f"--outfile={work / 'engine.mjs'}",
        ],
        cwd=ROOT,
        check=True,
        capture_output=True,
        text=True,
    )


@unittest.skipIf(NODE is None, "node is required for the surface engine test")
class SqlEngineTests(unittest.TestCase):
    def test_engine(self) -> None:
        if not ESBUILD.exists():
            self.skipTest("esbuild is not installed (run bun install)")
        with tempfile.TemporaryDirectory() as directory:
            work = Path(directory)
            bundle(work)
            result = subprocess.run(
                [NODE, "--input-type=module", "-e", RUNNER, str(work)],
                cwd=ROOT,
                check=False,
                capture_output=True,
                text=True,
                timeout=60,
            )
        self.assertEqual(result.returncode, 0, result.stderr)
        report = json.loads(result.stdout.strip().splitlines()[-1])
        self.assertTrue(report["ok"])
        self.assertEqual(len(report["checks"]), 9, report["checks"])


if __name__ == "__main__":
    unittest.main()
