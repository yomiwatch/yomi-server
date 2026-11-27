import { render, screen } from "@solidjs/testing-library";
import { describe, expect, it } from "vitest";
import App from "./App";

describe("App", () => {
  it("renders without crashing and shows the app name", () => {
    render(() => <App />);
    expect(screen.getByRole("img", { name: "Yomi" })).toBeTruthy();
  });
});
