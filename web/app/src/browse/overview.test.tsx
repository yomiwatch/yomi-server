import { cleanup, fireEvent, render, screen } from "@solidjs/testing-library";
import { afterEach, describe, expect, it, vi } from "vitest";
import { Overview } from "./Overview";

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

/** jsdom has no layout: let the overview report a height for its text. */
function heights(scroll: number, client: number) {
  vi.spyOn(HTMLElement.prototype, "scrollHeight", "get").mockReturnValue(scroll);
  vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockReturnValue(client);
}

describe("Overview", () => {
  it("has no More button when the text fits", () => {
    heights(72, 72);
    render(() => <Overview text="Sand." />);
    expect(screen.queryByRole("button")).toBeNull();
  });

  it("folds a long text with More and Less", () => {
    heights(300, 72);
    render(() => <Overview text={"A long story. ".repeat(80)} />);
    const p = document.querySelector(".banner-overview")!;
    fireEvent.click(screen.getByRole("button", { name: "More" }));
    expect(p.classList.contains("banner-overview-open")).toBe(true);
    expect(screen.getByRole("button", { name: "Less" }).getAttribute("aria-expanded")).toBe("true");
    fireEvent.click(screen.getByRole("button", { name: "Less" }));
    expect(p.classList.contains("banner-overview-open")).toBe(false);
  });
});
