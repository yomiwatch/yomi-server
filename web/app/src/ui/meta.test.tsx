// Meta (facts side by side, no separator glyph) and Badge (a flag such as New or Forced).
import { render } from "@solidjs/testing-library";
import { describe, expect, it } from "vitest";
import { Badge } from "./Badge";
import { Meta } from "./Meta";

const partsOf = (el: Element) => [...el.querySelectorAll(".meta-part")];

describe("Meta", () => {
  it("shows the parts without a separator glyph, the first as the lead", () => {
    const { container } = render(() => <Meta parts={["Movie", "2019", "2 h 5 min"]} />);
    const parts = partsOf(container);
    expect(parts.map((p) => p.textContent)).toEqual(["Movie", "2019", "2 h 5 min"]);
    expect(parts.map((p) => p.classList.contains("meta-lead"))).toEqual([true, false, false]);
    expect(container.textContent).not.toContain("·");
  });

  it("keeps the parts apart for screen readers with a hidden comma", () => {
    const { container } = render(() => <Meta parts={["Movie", "2019"]} />);
    const hidden = [...container.querySelectorAll(".sr-only")];
    expect(hidden.map((h) => h.textContent)).toEqual([", "]);
    expect(container.textContent).toBe("Movie, 2019");
  });

  it("leaves out empty parts", () => {
    const { container } = render(() => <Meta parts={["", "Series", undefined, false, null, "2020"]} />);
    expect(partsOf(container).map((p) => p.textContent)).toEqual(["Series", "2020"]);
    expect(container.querySelectorAll(".sr-only")).toHaveLength(1);
  });

  it("can lead with the last part, or with none", () => {
    const last = render(() => <Meta lead="last" parts={["S2 · E3", "The Bridge"]} />);
    expect(partsOf(last.container).map((p) => p.classList.contains("meta-lead"))).toEqual([false, true]);
    last.unmount();
    const none = render(() => <Meta lead="none" parts={["PIN", "Up to age 12"]} />);
    expect(none.container.querySelector(".meta-lead")).toBeNull();
  });

  it("takes elements as parts and adds its class", () => {
    const { container } = render(() => <Meta class="poster-caption" parts={["Dutch", <Badge>Forced</Badge>]} />);
    expect(container.querySelector(".meta.poster-caption")).not.toBeNull();
    expect(partsOf(container)[1].querySelector(".badge")?.textContent).toBe("Forced");
  });
});

describe("Badge", () => {
  it("is plain text, outlined by default", () => {
    const { getByText } = render(() => <Badge>4K</Badge>);
    const b = getByText("4K");
    expect(b.tagName).toBe("SPAN");
    expect(b.className).toBe("badge badge-outline");
  });

  it("can be filled in the accent colour, and passes its attributes on", () => {
    const { getByText } = render(() => (
      <Badge variant="accent" class="extra" aria-label="Age 12">
        New
      </Badge>
    ));
    const b = getByText("New");
    expect(b.className).toBe("badge badge-accent extra");
    expect(b.getAttribute("aria-label")).toBe("Age 12");
  });
});
