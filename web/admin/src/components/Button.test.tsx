import { cleanup, fireEvent, render, screen } from "@solidjs/testing-library";
import { afterEach, describe, expect, it, vi } from "vitest";
import Button from "./Button";

afterEach(cleanup);

describe("Button", () => {
  it("is a button of type button that calls onClick", () => {
    const onClick = vi.fn();
    render(() => <Button onClick={onClick}>Save</Button>);
    const b = screen.getByRole("button", { name: "Save" }) as HTMLButtonElement;
    expect(b.type).toBe("button");
    fireEvent.click(b);
    expect(onClick).toHaveBeenCalledTimes(1);
  });

  it("disables itself and ignores clicks while busy", () => {
    const onClick = vi.fn();
    render(() => (
      <Button busy onClick={onClick}>
        Save
      </Button>
    ));
    const b = screen.getByRole("button") as HTMLButtonElement;
    expect(b.disabled).toBe(true);
    expect(b.getAttribute("aria-busy")).toBe("true");
    fireEvent.click(b);
    expect(onClick).not.toHaveBeenCalled();
  });
});
