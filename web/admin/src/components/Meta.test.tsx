import { render } from "@solidjs/testing-library";
import { describe, expect, it } from "vitest";
import Meta from "./Meta";

describe("Meta", () => {
  it("shows each fact as its own element, without a separator character", () => {
    const { container } = render(() => <Meta class="row-sub" parts={["4K", undefined, "HDR10", false, "H.265"]} />);
    const meta = container.firstElementChild as HTMLElement;
    expect(meta.className).toBe("meta row-sub");
    expect([...meta.children].map((c) => c.textContent)).toEqual(["4K", "HDR10", "H.265"]);
    expect(meta.textContent).toBe("4KHDR10H.265");
  });
});
