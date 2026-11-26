// Checks the structure of the stylesheets (see css-blocks.mjs): fails on
// errors, prints warnings. Runs before build and test (npm "pre…" scripts).
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { blockProblems } from "./css-blocks.mjs";

let failed = false;
for (const name of ["theme.css", "ui/ui.css", "shell/shell.css", "account/account.css", "household/household.css", "browse/browse.css", "player/player.css", "pwa/pwa.css"]) {
  const file = fileURLToPath(new URL(`../src/${name}`, import.meta.url));
  for (const p of blockProblems(readFileSync(file, "utf8"))) {
    console.error(`check-css: ${p.level}: ${name}:${p.line}: ${p.message}`);
    if (p.level === "error") failed = true;
  }
}
if (failed) process.exit(1);
