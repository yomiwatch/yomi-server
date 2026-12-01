// Checks on the hand-written stylesheets for rules that broke before and
// that no component test can see (jsdom has no :hover and no layout).
import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { describe, expect, it } from "vitest";

interface Rule {
  selectors: string[];
  decls: Record<string, string>;
  /** Index in the file: a later rule wins over an equally specific earlier one. */
  order: number;
}

/** The style rules of `css` (also those inside @media), in file order. */
function rules(css: string): Rule[] {
  const text = css.replace(/\/\*[\s\S]*?\*\//g, "");
  const out: Rule[] = [];
  const re = /([^{}]+)\{([^{}]*)\}/g;
  let m: RegExpExecArray | null;
  while ((m = re.exec(text))) {
    let prelude = m[1].trim();
    // "@media (…) { .a { … }": the prelude of the first rule includes the at-rule.
    const at = prelude.lastIndexOf("{");
    if (at >= 0) prelude = prelude.slice(at + 1).trim();
    if (prelude.startsWith("@")) continue;
    const decls: Record<string, string> = {};
    for (const d of m[2].split(";")) {
      const i = d.indexOf(":");
      if (i > 0) decls[d.slice(0, i).trim()] = d.slice(i + 1).trim();
    }
    out.push({ selectors: prelude.split(",").map((s) => s.trim().replace(/\s+/g, " ")), decls, order: out.length });
  }
  return out;
}

function load(name: string): Rule[] {
  // Not new URL(…, import.meta.url): Vite turns that into an asset URL.
  return rules(readFileSync(join(dirname(fileURLToPath(import.meta.url)), name), "utf8"));
}

const all = [...load("theme.css"), ...load("components.css").map((r) => ({ ...r, order: r.order + 10_000 }))];

/** The rules that name exactly `selector`. */
function find(selector: string): Rule[] {
  return all.filter((r) => r.selectors.includes(selector));
}

/** The value `selector`'s rules give `prop` (the last one wins), undefined when none does. */
function value(selector: string, prop: string): string | undefined {
  const rs = find(selector).filter((r) => prop in r.decls);
  return rs.length ? rs[rs.length - 1].decls[prop] : undefined;
}

describe("focus indicator (F1)", () => {
  it("keeps the outline for controls in general", () => {
    expect(value(":focus-visible", "outline")).toBe("2px solid var(--accent)");
  });

  it.each([".input:focus-visible", ".code-box:focus-visible"])("%s shows one indicator: accent border plus an inset ring, no visible outline", (sel) => {
    // Transparent, not none: forced-colors mode draws it (box-shadow is dropped there).
    expect(value(sel, "outline")).toBe("2px solid transparent");
    expect(value(sel, "border-color")).toBe("var(--accent)");
    expect(value(sel, "box-shadow")).toBe("inset 0 0 0 1px var(--accent)");
  });

  it("an invalid input shows the focus too (the focus rule comes after the invalid one)", () => {
    const invalid = find('.input[aria-invalid="true"]').at(-1)!;
    const focus = find(".input:focus-visible").at(-1)!;
    expect(focus.order).toBeGreaterThan(invalid.order);
  });
});

describe("danger buttons (F6)", () => {
  it("a solid danger button keeps its dark text on hover", () => {
    expect(value(".btn-danger.btn-solid:hover:not(:disabled)", "color")).toBe("var(--on-accent)");
  });

  it("the muted disabled colour does not apply to the solid danger button", () => {
    expect(find(".btn-danger:disabled")).toEqual([]);
    expect(value(".btn-danger:not(.btn-solid):disabled", "color")).toBe("var(--muted)");
  });

  it("a small solid danger button keeps its padding", () => {
    expect(find(".btn-sm.btn-danger")).toEqual([]);
    expect(value(".btn-sm.btn-danger:not(.btn-solid)", "padding-left")).toBe("6px");
  });
});

describe("form layout (F8)", () => {
  it("fields side by side line up at the top", () => {
    const aligns = find(".form-row").map((r) => r.decls["align-items"]);
    expect(aligns).toContain("flex-start");
    expect(aligns).not.toContain("flex-end");
  });

  it("the error line under a field has a reserved height", () => {
    expect(value(".field-error", "min-height")).toBeDefined();
  });

  it("an error of the save bar sits above it, so the bar keeps its height under the pointer", () => {
    expect(value(".save-bar-error", "position")).toBe("absolute");
    expect(value(".save-bar-error", "bottom")).toMatch(/^calc\(100% \+ /);
    expect(value(".save-bar-error", "order")).toBeUndefined();
  });
});

describe("fonts (F9)", () => {
  const main = readFileSync(join(dirname(fileURLToPath(import.meta.url)), "main.tsx"), "utf8");
  const imports = [...main.matchAll(/import "@fontsource\/inter\/([^"]+)\.css";/g)].map((m) => m[1]);

  it("bundles only the Latin subset", () => {
    expect(imports.length).toBeGreaterThan(0);
    for (const i of imports) expect(i).toMatch(/^latin-\d+$/);
  });

  it("bundles exactly the weights the stylesheets use", () => {
    // 400 for body text, 700 for <strong> (bold) besides the declared ones.
    const used = new Set([400, 700]);
    for (const r of all) {
      const w = r.decls["font-weight"];
      if (w && /^\d+$/.test(w)) used.add(Number(w));
    }
    const bundled = imports.map((i) => Number(i.split("-")[1]));
    expect([...bundled].sort()).toEqual([...used].sort());
  });
});

describe("input with a button", () => {
  it("an input group stretches the button to the input's height", () => {
    expect(value(".input-group", "display")).toBe("flex");
    expect(value(".input-group", "align-items")).toBe("stretch");
    expect(value(".input-group .btn", "min-height")).toBe(value(".input", "min-height"));
  });

  it("the TMDB search button sits below the labels, as tall as the inputs", () => {
    expect(value(".tmdb-search-button", "margin-top")).toBe("29px");
    expect(value(".tmdb-search-button", "min-height")).toBe(value(".input", "min-height"));
  });
});

describe("page header", () => {
  it("keeps the action at the top, level with the title, whatever the intro's length", () => {
    expect(value(".page-header", "align-items")).toBe("flex-start");
  });
});

describe("select arrow", () => {
  const px = (v: string | undefined) => Number(/(\d+)px/.exec(v ?? "")![1]);

  it("has room from the right edge, and the text stops before it", () => {
    const [left, right] = value(".select", "background-position")!.split(",").map((p) => p.trim());
    // The arrow's right half ends this far from the padding edge.
    expect(px(right)).toBeGreaterThanOrEqual(16);
    expect(px(right)).toBeLessThanOrEqual(18);
    expect(px(left)).toBe(px(right) + 5);
    expect(px(value(".select", "padding-right"))).toBeGreaterThanOrEqual(px(left) + 5 + 10);
  });

  it("keeps that room when invalid (the invalid padding would otherwise win)", () => {
    expect(px(value('.select[aria-invalid="true"]', "padding-right"))).toBeGreaterThanOrEqual(40);
  });
});

describe("loading and the save bar", () => {
  it("page loading appears only after a short delay", () => {
    expect(value(".page-loading", "animation")).toMatch(/ 0\.4s both$/);
    expect(value(".page-loading", "justify-content")).toBe("center");
  });

  it("the save bar slides in, stays sticky and is accent-tinted while there are unsaved changes", () => {
    expect(value(".save-bar", "position")).toBe("sticky");
    const animations = find(".save-bar").map((r) => r.decls.animation).filter(Boolean);
    expect(animations[0]).toMatch(/^save-bar-in /);
    // The reduced-motion rule (in @media) comes after it.
    expect(animations.at(-1)).toBe("none");
    expect(value(".save-bar-dirty", "border-color")).toBe("var(--accent)");
    expect(value(".save-bar-dirty", "background")).toContain("var(--accent-tint)");
  });
});
