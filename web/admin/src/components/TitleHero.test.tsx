import { MemoryRouter, Route } from "@solidjs/router";
import { cleanup, fireEvent, render, screen } from "@solidjs/testing-library";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { TitleDetail } from "../api/types";
import TitleHero from "./TitleHero";

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

/** jsdom has no layout: let the overview report a height for its text. */
function heights(scroll: number, client: number) {
  vi.spyOn(HTMLElement.prototype, "scrollHeight", "get").mockReturnValue(scroll);
  vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockReturnValue(client);
}

function show(overview: string) {
  const item = { id: 7, kind: "movie", title: "Dune", overview, poster: "", backdrop: "" } as unknown as TitleDetail;
  render(() => (
    <MemoryRouter root={() => <TitleHero item={item} meta={[]} badges={[]} onEdit={() => {}} menu={[]} />}>
      <Route path="/" component={() => null} />
    </MemoryRouter>
  ));
  return document.querySelector(".title-hero-overview") as HTMLElement;
}

describe("TitleHero overview", () => {
  it("has no More button when the text fits in 4 lines", () => {
    heights(80, 80);
    show("Sand.");
    expect(screen.queryByRole("button", { name: "More" })).toBeNull();
  });

  it("folds a long text with More and Less", () => {
    heights(300, 99);
    const p = show("A long story. ".repeat(80));
    const more = screen.getByRole("button", { name: "More" });
    expect(more.getAttribute("aria-expanded")).toBe("false");
    expect(p.classList.contains("title-hero-overview-open")).toBe(false);
    fireEvent.click(more);
    expect(p.classList.contains("title-hero-overview-open")).toBe(true);
    fireEvent.click(screen.getByRole("button", { name: "Less" }));
    expect(p.classList.contains("title-hero-overview-open")).toBe(false);
    expect(screen.getByRole("button", { name: "More" })).toBeTruthy();
  });
});
