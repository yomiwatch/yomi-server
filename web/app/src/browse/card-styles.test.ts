// The cards' hover look is driven by the card's container, not by its link: the "⋯" button and
// its menu are siblings of the link, and pointing at them must not drop the card's ring.
import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";

const css = (name: string) => readFileSync(new URL(name, import.meta.url), "utf8");
const browse = css("./browse.css");
const ui = css("../ui/ui.css");
const shell = css("../shell/shell.css");

describe("card hover styles", () => {
  it("ring the picture on hover of the whole tile, not only of the link", () => {
    expect(browse).not.toMatch(/\.poster:hover \.poster-image/);
    expect(browse).not.toMatch(/\.wide:hover \.wide-(image|play)/);
    expect(browse).not.toMatch(/\.episode:hover \.episode-image/);
    expect(browse).toMatch(/\.tile:hover \.poster-image/);
    expect(browse).toMatch(/\.tile:hover \.wide-image/);
    expect(browse).toMatch(/\.tile:hover \.wide-play/);
    expect(browse).toMatch(/\.tile:hover \.episode-image/);
  });

  it("keep the card's look while its menu is open", () => {
    expect(browse).toMatch(/\.tile\.tile-menu-open \.poster-image/);
    expect(browse).toMatch(/\.tile\.tile-menu-open \.wide-image/);
    expect(browse).toMatch(/\.tile\.tile-menu-open \.wide-play/);
    expect(browse).toMatch(/\.tile\.tile-menu-open \.episode-image/);
  });
});

describe("header styles", () => {
  it("give the logo no hover effect, only a focus ring", () => {
    expect(ui + shell).not.toMatch(/\.shell-brand:hover/);
    expect(shell).toMatch(/\.shell-brand:focus-visible/);
  });
});
