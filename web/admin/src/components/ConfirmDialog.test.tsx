import { cleanup, fireEvent, render, screen } from "@solidjs/testing-library";
import { afterEach, describe, expect, it, vi } from "vitest";
import { createSignal } from "solid-js";
import userEvent from "@testing-library/user-event";
import ConfirmDialog from "./ConfirmDialog";
import { createAction } from "../forms";

afterEach(cleanup);

function setup() {
  const onConfirm = vi.fn();
  const onClose = vi.fn();
  render(() => (
    <ConfirmDialog
      open
      title="Delete profile?"
      message="Daan's progress will be lost."
      confirmLabel="Delete"
      danger
      onConfirm={onConfirm}
      onClose={onClose}
    />
  ));
  return { onConfirm, onClose };
}

describe("ConfirmDialog", () => {
  it("focuses Cancel, not the confirm button", () => {
    setup();
    expect(document.activeElement).toBe(screen.getByRole("button", { name: "Cancel" }));
  });

  it("does not confirm on a stray Enter", async () => {
    const { onConfirm, onClose } = setup();
    const userEvent = (await import("@testing-library/user-event")).default;
    await userEvent.setup().keyboard("{Enter}");
    expect(onConfirm).not.toHaveBeenCalled();
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("confirms with the confirm button and cancels with Cancel", () => {
    const { onConfirm, onClose } = setup();
    fireEvent.click(screen.getByRole("button", { name: "Delete" }));
    expect(onConfirm).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("shows the message", () => {
    setup();
    expect(screen.getByText("Daan's progress will be lost.")).toBeTruthy();
  });
});

describe("ConfirmDialog with an async action", () => {
  it("keeps focus in the dialog while busy and closes on Escape afterwards", async () => {
    const user = userEvent.setup();
    let finish!: () => void;
    const onClose = vi.fn();
    const [open, setOpen] = createSignal(true);
    render(() => {
      const action = createAction(() => new Promise<void>((res) => (finish = res)));
      return (
        <ConfirmDialog
          open={open()}
          title="Delete?"
          message="m"
          confirmLabel="Delete"
          danger
          busy={action.pending()}
          onConfirm={() => void action.run()}
          onClose={() => {
            onClose();
            setOpen(false);
          }}
        />
      );
    });
    const confirm = screen.getByRole("button", { name: "Delete" });
    confirm.focus();
    await user.keyboard("{Enter}");
    expect(confirm.getAttribute("aria-busy")).toBe("true");
    expect(confirm.getAttribute("aria-disabled")).toBe("true");
    expect((confirm as HTMLButtonElement).disabled).toBe(false);
    expect(screen.getByRole("dialog").contains(document.activeElement)).toBe(true);
    finish();
    await Promise.resolve();
    await Promise.resolve();
    expect(confirm.getAttribute("aria-busy")).toBeNull();
    await user.keyboard("{Escape}");
    expect(onClose).toHaveBeenCalledTimes(1);
  });
});
