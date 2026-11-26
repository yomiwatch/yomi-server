// Checks the structure of the stylesheets (see css-blocks.mjs): fails on
// errors, prints warnings. Runs before build and test (npm "pre…" scripts).
import { readdirSync, readFileSync } from "node:fs";
import { sep } from "node:path";
import { fileURLToPath } from "node:url";
import { blockProblems } from "./css-blocks.mjs";

const root = fileURLToPath(new URL("../src/", import.meta.url));
// Every stylesheet under src, found by walking, so none can be left off a list.
const files = readdirSync(root, { recursive: true })
  .map((f) => String(f).split(sep).join("/"))
  .filter((f) => f.endsWith(".css"))
  .sort();
if (files.length === 0) {
  console.error("check-css: no stylesheets found under src");
  process.exit(1);
}

let failed = false;
for (const name of files) {
  for (const p of blockProblems(readFileSync(root + name, "utf8"))) {
    console.error(`check-css: ${p.level}: ${name}:${p.line}: ${p.message}`);
    if (p.level === "error") failed = true;
  }
}
if (failed) process.exit(1);
console.log(`check-css: ${files.length} stylesheets checked`);
