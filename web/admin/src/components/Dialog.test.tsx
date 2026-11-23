import { cleanup, fireEvent, render, screen } from "@solidjs/testing-library";
import { createSignal, Show } from "solid-js";
import { afterEach, describe, expect, it, vi } from "vitest";
import Dialog from "./Dialog";

afterEach(cleanup);

function setup() {
  const onClose = vi.fn();
  const [open, setOpen] = createSignal(false);
  render(() => (
    <>
      <button type="button" onClick={() => setOpen(true)}>
        Open
      </button>
      <Dialog
        open={open()}
        title="Edit profile"
        onClose={() => {
          onClose();
          setOpen(false);
        }}
        footer={<button type="button">Save</button>}
      >
        <label for="n">Name</label>
        <input id="n" />
      </Dialog>
    </>
  ));
  const opener = screen.getByText("Open");
  opener.focus();
  fireEvent.click(opener);
  return { onClose, opener, setOpen };
}

describe("Dialog", () => {
  it("is a labelled modal dialog that focuses its first field", () => {
    setup();
    const dialog = screen.getByRole("dialog");
    expect(dialog.getAttribute("aria-modal")).toBe("true");
    expect(document.getElementById(dialog.getAttribute("aria-labelledby")!)?.textContent).toBe("Edit profile");
    expect(document.activeElement).toBe(screen.getByLabelText("Name"));
  });

  it("traps Tab and Shift+Tab", () => {
    setup();
    const close = screen.getByRole("button", { name: "Close" });
    const save = screen.getByText("Save");
    save.focus();
    fireEvent.keyDown(save, { key: "Tab" });
    expect(document.activeElement).toBe(close);
    fireEvent.keyDown(close, { key: "Tab", shiftKey: true });
    expect(document.activeElement).toBe(save);
  });

  it("closes on Escape and returns focus to the opener", () => {
    const { onClose, opener } = setup();
    fireEvent.keyDown(screen.getByLabelText("Name"), { key: "Escape" });
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(document.activeElement).toBe(opener);
  });

  it("closes with the close button", () => {
    const { onClose } = setup();
    fireEvent.click(screen.getByRole("button", { name: "Close" }));
    expect(onClose).toHaveBeenCalledTimes(1);
  });
});

describe("Dialog nested", () => {
  it("keeps Tab inside the inner dialog", async () => {
    const userEvent = (await import("@testing-library/user-event")).default;
    const user = userEvent.setup();
    const [inner, setInner] = createSignal(false);
    render(() => (
      <Dialog open title="Outer" onClose={() => {}} footer={<button type="button" onClick={() => setInner(true)}>Delete</button>}>
        <input aria-label="Outer field" />
        <Dialog open={inner()} title="Inner" onClose={() => setInner(false)} footer={<button type="button">Confirm</button>}>
          <p>Sure?</p>
        </Dialog>
      </Dialog>
    ));
    await user.click(screen.getByText("Delete"));
    const innerDialog = screen.getByRole("dialog", { name: "Inner" });
    const innerClose = innerDialog.querySelector("button")!;
    const confirm = screen.getByText("Confirm");
    expect(document.activeElement).toBe(innerClose);
    await user.tab();
    expect(document.activeElement).toBe(confirm);
    await user.tab();
    expect(document.activeElement).toBe(innerClose);
    await user.tab({ shift: true });
    expect(document.activeElement).toBe(confirm);
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog", { name: "Inner" })).toBeNull();
    expect(screen.getByRole("dialog", { name: "Outer" })).toBeTruthy();
    expect(document.activeElement).toBe(screen.getByText("Delete"));
  });

  it("returns focus to #main when the opener is gone", () => {
    const [open, setOpen] = createSignal(false);
    const [showOpener, setShowOpener] = createSignal(true);
    render(() => (
      <>
        <main id="main" tabindex="-1" />
        <Show when={showOpener()}>
          <button type="button" onClick={() => setOpen(true)}>Open</button>
        </Show>
        <Dialog open={open()} title="T" onClose={() => setOpen(false)}>
          <p>x</p>
        </Dialog>
      </>
    ));
    const opener = screen.getByText("Open");
    opener.focus();
    fireEvent.click(opener);
    setShowOpener(false);
    setOpen(false);
    expect(document.activeElement).toBe(document.getElementById("main"));
  });
});

describe("Dialog footer", () => {
  it("builds the footer once", () => {
    let built = 0;
    function Footer() {
      built++;
      return <button type="button">Save</button>;
    }
    render(() => (
      <Dialog open title="Edit profile" onClose={() => {}} footer={<Footer />}>
        <input aria-label="Name" />
      </Dialog>
    ));
    expect(screen.getAllByRole("button", { name: "Save" })).toHaveLength(1);
    expect(built).toBe(1);
  });
});
