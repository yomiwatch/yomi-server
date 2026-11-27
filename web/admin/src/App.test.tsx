import { render, screen } from "@solidjs/testing-library";
import { describe, expect, it } from "vitest";
import App from "./App";

describe("App", () => {
  it("renders without crashing: a loading status, no card that looks like a sign-in page", () => {
    render(() => <App />);
    expect(screen.getByRole("status")).toBeTruthy();
    expect(screen.queryByRole("img", { name: "Yomi" })).toBeNull();
    expect(document.querySelector(".auth-card")).toBeNull();
  });
});
