import { cleanup, fireEvent, render, screen } from "@solidjs/testing-library";
import { afterEach, describe, expect, it, vi } from "vitest";
import ConfirmDialog from "./ConfirmDialog";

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

  it("does not confirm on a stray Enter", () => {
    const { onConfirm } = setup();
    fireEvent.keyDown(document.activeElement!, { key: "Enter" });
    fireEvent.keyUp(document.activeElement!, { key: "Enter" });
    expect(onConfirm).not.toHaveBeenCalled();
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
