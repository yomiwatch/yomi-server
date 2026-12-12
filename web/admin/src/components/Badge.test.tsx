import { render } from "@solidjs/testing-library";
import { describe, expect, it } from "vitest";
import Badge from "./Badge";

describe("Badge", () => {
  it("is a plain text span, outlined by default", () => {
    const { container } = render(() => <Badge>HDR10</Badge>);
    const b = container.firstElementChild as HTMLElement;
    expect(b.tagName).toBe("SPAN");
    expect(b.className).toBe("badge");
    expect(b.textContent).toBe("HDR10");
  });

  it("has an accent variant and takes an extra class", () => {
    const { container } = render(() => (
      <Badge accent class="x">
        New
      </Badge>
    ));
    expect((container.firstElementChild as HTMLElement).className).toBe("badge badge-accent x");
  });
});
