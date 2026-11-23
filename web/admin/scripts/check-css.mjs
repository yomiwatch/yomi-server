// Checks that the stylesheets have balanced blocks. Nothing else does: an
// unclosed block silently swallows every rule after it (it once hid all
// Settings styles). Runs before build and test (npm "pre…" scripts).
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

/** Problems with the { } nesting of `css`; rules nest at most inside @media. */
export function blockProblems(css) {
  // Comments are blanked but keep their line breaks, so line numbers stay right.
  const text = css.replace(/\/\*[\s\S]*?\*\//g, (c) => c.replace(/[^\n]/g, " "));
  const problems = [];
  let depth = 0;
  let line = 1;
  for (const c of text) {
    if (c === "\n") line++;
    else if (c === "{") depth++;
    else if (c === "}") depth--;
    else continue;
    if (depth < 0) {
      problems.push(`extra } at line ${line}`);
      depth = 0;
    } else if (depth > 2) {
      problems.push(`block opened inside a rule at line ${line}`);
      depth = 2;
    }
  }
  if (depth !== 0) problems.push(`${depth} unclosed block(s) at the end`);
  return problems;
}

let failed = false;
for (const name of ["theme.css", "components.css"]) {
  const file = fileURLToPath(new URL(`../src/${name}`, import.meta.url));
  for (const p of blockProblems(readFileSync(file, "utf8"))) {
    console.error(`check-css: ${name}: ${p}`);
    failed = true;
  }
}
if (failed) process.exit(1);
