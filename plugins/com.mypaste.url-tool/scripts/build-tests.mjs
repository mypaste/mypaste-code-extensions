#!/usr/bin/env node
/**
 * Bundle the page's pure conversion module for the node test runner. The
 * tests exercise the same source the page ships, not a second copy.
 *
 * Usage: node scripts/build-tests.mjs
 */
import { build } from "esbuild";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
await build({
  entryPoints: [path.join(root, "src", "tools.ts")],
  outfile: path.join(root, ".test-build", "tools.mjs"),
  bundle: true,
  format: "esm",
  platform: "neutral",
  target: "es2022",
  logLevel: "silent",
});
console.log(".test-build/tools.mjs");
