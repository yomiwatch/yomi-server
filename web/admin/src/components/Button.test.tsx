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

  it("ignores clicks while busy but stays focusable", () => {
    const onClick = vi.fn();
    render(() => (
      <Button busy onClick={onClick}>
        Save
      </Button>
    ));
    const b = screen.getByRole("button") as HTMLButtonElement;
    expect(b.disabled).toBe(false);
    expect(b.getAttribute("aria-disabled")).toBe("true");
    expect(b.getAttribute("aria-busy")).toBe("true");
    b.focus();
    fireEvent.click(b);
    expect(onClick).not.toHaveBeenCalled();
    expect(document.activeElement).toBe(b);
  });

  it("does not submit its form while busy", () => {
    const onSubmit = vi.fn((e: Event) => e.preventDefault());
    render(() => (
      <form onSubmit={onSubmit}>
        <Button type="submit" busy>
          Save
        </Button>
      </form>
    ));
    fireEvent.click(screen.getByRole("button"));
    expect(onSubmit).not.toHaveBeenCalled();
  });

  it("is really disabled with the disabled prop", () => {
    render(() => <Button disabled>Save</Button>);
    expect((screen.getByRole("button") as HTMLButtonElement).disabled).toBe(true);
  });
});
