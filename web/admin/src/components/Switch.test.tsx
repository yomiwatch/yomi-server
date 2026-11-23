import { cleanup, fireEvent, render, screen } from "@solidjs/testing-library";
import { createSignal } from "solid-js";
import { afterEach, describe, expect, it } from "vitest";
import Switch from "./Switch";

afterEach(cleanup);

describe("Switch", () => {
  it("is a switch that toggles", () => {
    const [on, setOn] = createSignal(false);
    render(() => <Switch checked={on()} onChange={setOn} label="PIN" />);
    const s = screen.getByRole("switch", { name: "PIN" });
    expect(s.getAttribute("aria-checked")).toBe("false");
    fireEvent.click(s);
    expect(on()).toBe(true);
    expect(s.getAttribute("aria-checked")).toBe("true");
  });
});
