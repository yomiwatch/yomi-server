// Structure checks for the hand-written stylesheets (used by check-css.mjs).
// Nothing else checks them: an unclosed block silently swallows every rule
// after it, and a comment that ends up inside a selector (a merge slip)
// silently changes what the rule applies to.

/**
 * Finds structure problems in `css`. Errors: an extra `}`, a block left
 * open, a block opened inside a style rule (no CSS nesting here). At-rule
 * blocks (@media, @supports, @keyframes …) may contain anything. Warning: a
 * comment between selector parts. Each problem has the 1-based line of the
 * block (or comment) it is about. Error too: a style rule with :hover that is
 * not inside @media (hover: hover) (sticky hover after a tap).
 * @param {string} css
 * @returns {{ level: "error" | "warning", line: number, message: string }[]}
 */
export function blockProblems(css) {
  const problems = [];
  const blank = (s) => s.replace(/[^\n]/g, " ");
  const lineAt = (i) => css.slice(0, i).split("\n").length;

  // Comments, then strings and url(...), are blanked (line breaks kept), so
  // braces inside them don't count and offsets stay the same.
  let text = css;
  const comments = [];
  text = text.replace(/\/\*[\s\S]*?\*\//g, (c, i) => {
    comments.push(i);
    return blank(c);
  });
  text = text.replace(/"(?:[^"\\\n]|\\.)*"|'(?:[^'\\\n]|\\.)*'/g, blank);
  text = text.replace(/url\(\s*[^)]*\)/gi, blank);

  // A comment inside a selector: selector text both before and after it.
  for (const i of comments) {
    const end = css.indexOf("*/", i) + 2;
    const before = text.slice(0, i);
    const start = Math.max(before.lastIndexOf("{"), before.lastIndexOf("}"), before.lastIndexOf(";")) + 1;
    const after = text.slice(end);
    const next = after.search(/[{};]/);
    if (before.slice(start).trim() !== "" && next >= 0 && after[next] === "{" && after.slice(0, next).trim() !== "") {
      problems.push({ level: "warning", line: lineAt(i), message: "comment between selector parts" });
    }
  }

  /** @type {{ at: boolean, line: number, hover: boolean, reported?: boolean }[]} */
  const stack = [];
  let preludeStart = 0;
  for (let i = 0; i < text.length; i++) {
    const c = text[i];
    if (c === "{") {
      const prelude = text.slice(preludeStart, i).trim();
      const parent = stack[stack.length - 1];
      if (parent && !parent.at && !parent.reported) {
        parent.reported = true;
        problems.push({ level: "error", line: parent.line, message: "block not closed before the next rule starts" });
      }
      const at = prelude.startsWith("@");
      if (!at && /:hover\b/.test(prelude) && !stack.some((b) => b.hover)) {
        problems.push({ level: "error", line: lineAt(i), message: ":hover outside @media (hover: hover)" });
      }
      stack.push({ at, line: lineAt(i), hover: at && /^@media\b.*\(\s*hover\s*:\s*hover\s*\)/.test(prelude) });
      preludeStart = i + 1;
    } else if (c === "}") {
      if (stack.length === 0) problems.push({ level: "error", line: lineAt(i), message: "extra }" });
      else stack.pop();
      preludeStart = i + 1;
    } else if (c === ";") {
      preludeStart = i + 1;
    }
  }
  if (stack.length > 0) {
    problems.push({ level: "error", line: stack[0].line, message: `${stack.length} block(s) left open (outermost here)` });
  }
  return problems.sort((a, b) => a.line - b.line);
}
