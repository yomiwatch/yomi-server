import { render } from "@solidjs/testing-library";
import { describe, expect, it } from "vitest";
import Meta from "./Meta";

describe("Meta", () => {
  it("shows each fact as its own element, without a separator character", () => {
    const { container } = render(() => <Meta class="row-sub" parts={["4K", undefined, "HDR10", false, "", null, "H.265"]} />);
    const meta = container.firstElementChild as HTMLElement;
    expect(meta.className).toBe("meta row-sub");
    expect([...meta.children].map((c) => c.firstChild?.textContent)).toEqual(["4K", "HDR10", "H.265"]);
    // Screen readers hear "4K, HDR10, H.265": a hidden comma after each but the last.
    expect(meta.textContent).toBe("4K, HDR10, H.265");
    expect([...meta.querySelectorAll(".sr-only")].map((c) => c.textContent)).toEqual([", ", ", "]);
  });

  it("marks a line whose first part leads", () => {
    const { container } = render(() => <Meta lead parts={["English", "E-AC-3 5.1"]} />);
    expect((container.firstElementChild as HTMLElement).className).toBe("meta meta-lead");
  });

  it("takes elements as parts", () => {
    const { container } = render(() => <Meta parts={["SRT", <b>Forced</b>]} />);
    expect(container.querySelector("b")?.textContent).toBe("Forced");
    expect(container.textContent).toBe("SRT, Forced");
  });
});
