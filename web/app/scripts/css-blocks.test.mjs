import { describe, expect, it } from "vitest";
import { blockProblems } from "./css-blocks.mjs";

const errors = (css) => blockProblems(css).filter((p) => p.level === "error");
const warnings = (css) => blockProblems(css).filter((p) => p.level === "warning");

describe("blockProblems", () => {
  it("accepts rules, @media and nested at-rules", () => {
    const css = `.a { color: red; }
@media (max-width: 10px) {
  .b { color: blue; }
  @supports (display: grid) {
    .c { display: grid; }
  }
}
@keyframes spin { to { transform: rotate(1turn); } }`;
    expect(blockProblems(css)).toEqual([]);
  });

  it("ignores braces in comments, strings and url()", () => {
    const css = `/* { */
.a::before { content: "}"; }
.b { background: url(data:image/svg+xml;x={}); }
.c { content: '{'; }`;
    expect(blockProblems(css)).toEqual([]);
  });

  it("reports a rule left open inside @media at the rule's line", () => {
    const css = `@media (x) {
  .a {
    color: red;
.b { color: blue; }`;
    const e = errors(css);
    expect(e[0]).toEqual({ level: "error", line: 1, message: "2 block(s) left open (outermost here)" });
    expect(e.some((p) => p.line === 2 && p.message.startsWith("block not closed"))).toBe(true);
  });

  it("reports an extra } at its line", () => {
    expect(errors(".a { }\n}\n")).toEqual([{ level: "error", line: 2, message: "extra }" }]);
  });

  it("warns about a comment between selector parts", () => {
    const css = `.form-row > .field,
.form-row > /* the max field */
.settings-max {
  flex: 1;
}`;
    expect(errors(css)).toEqual([]);
    expect(warnings(css)).toEqual([{ level: "warning", line: 2, message: "comment between selector parts" }]);
  });

  it("does not warn about comments before a rule or inside declarations", () => {
    const css = `/* heading */
.a {
  /* why */
  color: red; /* note */
}`;
    expect(blockProblems(css)).toEqual([]);
  });
  it("reports :hover outside @media (hover: hover), also inside another @media", () => {
    const css = `.a:hover { color: red; }
@media (max-width: 10px) {
  .b, .b:hover { color: blue; }
}
@media (hover: hover) {
  .c:hover { color: green; }
}
@media (max-width: 10px) {
  @media (hover: hover) {
    .d:hover { color: green; }
  }
}
/* .e:hover { } in a comment */
.f::before { content: ":hover"; }`;
    expect(errors(css)).toEqual([
      { level: "error", line: 1, message: ":hover outside @media (hover: hover)" },
      { level: "error", line: 3, message: ":hover outside @media (hover: hover)" },
    ]);
  });
});
