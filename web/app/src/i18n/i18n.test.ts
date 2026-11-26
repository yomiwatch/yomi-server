import { describe, expect, it } from "vitest";
import en from "./en.json";
import nl from "./nl.json";
import { codes } from "./codes.generated";
import { errorText, hasKey } from "./index";

const enCat = en as Record<string, string>;
const nlCat = nl as Record<string, string>;

describe("catalogs", () => {
  it("have identical key sets", () => {
    expect(Object.keys(nlCat).sort()).toEqual(Object.keys(enCat).sort());
  });

  it("translate every error code in both languages", () => {
    const missing = codes.flatMap((c) => [
      ...(`errors.${c}` in enCat ? [] : [`en errors.${c}`]),
      ...(`errors.${c}` in nlCat ? [] : [`nl errors.${c}`]),
    ]);
    expect(codes.length).toBeGreaterThan(40);
    for (const c of ["user_unauthorized", "invalid_credentials", "not_household_manager", "user_is_manager"]) {
      expect(codes).toContain(c);
    }
    expect(missing).toEqual([]);
  });
});

describe("lookup", () => {
  it("finds known keys and texts for error codes", () => {
    expect(hasKey("errors.invalid_credentials")).toBe(true);
    expect(errorText("invalid_credentials")).toBe("Wrong username or password");
    expect(errorText("nope")).toBe("Something went wrong (nope)");
  });
});
