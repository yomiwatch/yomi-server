import { cleanup, fireEvent, render, screen } from "@solidjs/testing-library";
import { createSignal } from "solid-js";
import { afterEach, describe, expect, it } from "vitest";
import userEvent from "@testing-library/user-event";
import CodeInput from "./CodeInput";

afterEach(cleanup);

function setup(initial = "") {
  const [value, setValue] = createSignal(initial);
  render(() => <CodeInput value={value()} onInput={setValue} />);
  const boxes = screen.getAllByRole("textbox") as HTMLInputElement[];
  return { value, boxes };
}

describe("CodeInput", () => {
  it("is a labelled group of six boxes", () => {
    const { boxes } = setup();
    expect(boxes).toHaveLength(6);
    expect(screen.getByRole("group", { name: "Pairing code" })).toBeTruthy();
    expect(boxes[2].getAttribute("aria-label")).toBe("Character 3 of 6");
  });

  it("fills all boxes from a pasted code", () => {
    const { value, boxes } = setup();
    fireEvent.paste(boxes[0], { clipboardData: { getData: () => "k7p m4q" } });
    expect(value()).toBe("K7PM4Q");
    expect(boxes.map((b) => b.value).join("")).toBe("K7PM4Q");
  });

  it("uppercases typed characters and moves on", () => {
    const { value, boxes } = setup();
    boxes[0].focus();
    fireEvent.input(boxes[0], { target: { value: "k" } });
    expect(value()).toBe("K");
    expect(boxes[0].value).toBe("K");
    expect(document.activeElement).toBe(boxes[1]);
  });

  it("rejects characters outside the alphabet", () => {
    const { value, boxes } = setup();
    for (const c of ["0", "O", "1", "I", "o", "i", "-"]) {
      fireEvent.input(boxes[0], { target: { value: c } });
      expect(value()).toBe("");
      expect(boxes[0].value).toBe("");
    }
  });

  it("moves left and clears the previous box on Backspace in an empty box", () => {
    const { value, boxes } = setup("K7P");
    boxes[3].focus();
    fireEvent.keyDown(boxes[3], { key: "Backspace" });
    expect(value()).toBe("K7");
    expect(document.activeElement).toBe(boxes[2]);
    expect(boxes[2].value).toBe("");
  });

  it("clears a filled box on Backspace", () => {
    const { value, boxes } = setup("K7P");
    boxes[2].focus();
    fireEvent.keyDown(boxes[2], { key: "Backspace" });
    expect(value()).toBe("K7");
    expect(document.activeElement).toBe(boxes[2]);
  });
});

describe("CodeInput tab order", () => {
  it("has one tab stop: the first empty box", () => {
    const { boxes } = setup("K7P");
    expect(boxes.map((b) => b.tabIndex)).toEqual([-1, -1, -1, 0, -1, -1]);
  });

  it("lets Tab leave a partly filled code", async () => {
    const user = userEvent.setup();
    const [value, setValue] = createSignal("K7");
    render(() => (
      <>
        <button type="button">Before</button>
        <CodeInput value={value()} onInput={setValue} />
        <button type="button">After</button>
      </>
    ));
    screen.getByText("Before").focus();
    await user.tab();
    expect(document.activeElement).toBe(screen.getAllByRole("textbox")[2]);
    await user.tab();
    expect(document.activeElement).toBe(screen.getByText("After"));
    await user.tab({ shift: true });
    expect(document.activeElement).toBe(screen.getAllByRole("textbox")[2]);
  });
});
