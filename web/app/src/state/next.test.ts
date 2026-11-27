import { describe, expect, it } from "vitest";
import { safeNext } from "./next";

describe("safeNext", () => {
  it.each(["/admin/", "/admin/users", "/web/account"])("accepts %s", (p) => {
    expect(safeNext(p)).toBe(p);
  });

  it.each([
    "//evil.example/x",
    "https://evil.example/",
    "/admin/..//x",
    "/admin/../other",
    "/web/%2e%2e/other",
    "/\\evil",
    "/admin\\x",
    "/admin%2f..%2f",
    "/admin/\u0000x",
    "/admin/\nx",
    "javascript:alert(1)",
    "/other",
    "/administrator/",
    "",
    null,
  ])("refuses %j", (p) => {
    expect(safeNext(p)).toBeNull();
  });

  it("keeps the query", () => {
    expect(safeNext("/web/title/3?x=1")).toBe("/web/title/3?x=1");
  });
});
