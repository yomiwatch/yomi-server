import { describe, expect, it } from "vitest";
import { bannerPosition } from "./focus";

describe("bannerPosition", () => {
  const images = { backdrop: "/api/v1/images/b", backdropFocus: { x: 0.8, y: 0.25 } };
  it("centres on the faces of the backdrop", () => {
    expect(bannerPosition(images, "/api/v1/images/b")).toBe("80% 25%");
  });
  it("leaves another picture (an episode still) and an unknown focus to the stylesheet", () => {
    expect(bannerPosition(images, "/api/v1/images/still")).toBeUndefined();
    expect(bannerPosition({ backdrop: "/api/v1/images/b" }, "/api/v1/images/b")).toBeUndefined();
    expect(bannerPosition(images, "")).toBeUndefined();
  });
});
