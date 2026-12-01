import { cleanup, render, screen } from "@solidjs/testing-library";
import { afterEach, describe, expect, it } from "vitest";
import PageLoading from "./PageLoading";

afterEach(cleanup);

describe("PageLoading", () => {
  it("is a Loading… status in the centred, delayed wrapper", () => {
    const { container } = render(() => <PageLoading />);
    expect(screen.getByRole("status").textContent).toBe("Loading…");
    expect(container.firstElementChild!.className).toBe("page-loading");
  });

  it("has less room in a section", () => {
    const { container } = render(() => <PageLoading compact />);
    expect(container.firstElementChild!.classList.contains("page-loading-compact")).toBe(true);
  });
});
