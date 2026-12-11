import { describe, expect, it } from "vitest";
import { fieldLabel } from "./ProviderDialog";

describe("fieldLabel", () => {
  it("labels every built-in provider field", () => {
    expect(fieldLabel("tmdb", "key")).toBe("Own API key");
    expect(fieldLabel("opensubtitles", "username")).toBe("User name");
    expect(fieldLabel("theintrodb", "apiKey")).toBe("API key");
  });
});
