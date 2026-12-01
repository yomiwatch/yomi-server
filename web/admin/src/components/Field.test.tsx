import { cleanup, render, screen } from "@solidjs/testing-library";
import { createSignal } from "solid-js";
import { afterEach, describe, expect, it } from "vitest";
import Field from "./Field";
import Select from "./Select";

afterEach(cleanup);

describe("Field", () => {
  it("wires label, hint and error to the input", () => {
    render(() => <Field label="Name" hint="1 to 64 characters" error="Too long" value="x" />);
    const input = screen.getByLabelText("Name");
    expect(input.getAttribute("aria-invalid")).toBe("true");
    const described = input.getAttribute("aria-describedby")!.split(" ").map((id) => document.getElementById(id)?.textContent?.trim());
    expect(described).toEqual(["1 to 64 characters", "Too long"]);
    expect(screen.getByRole("alert").textContent).toContain("Too long");
  });

  it("reserves the error line, so the form does not move when an error appears", () => {
    const [error, setError] = createSignal<string>();
    const { container } = render(() => <Field label="Name" value="x" error={error()} />);
    const slot = container.querySelector(".field-error");
    expect(slot).not.toBeNull();
    expect(slot!.textContent).toBe("");
    expect(screen.getByLabelText("Name").hasAttribute("aria-describedby")).toBe(false);
    setError("Too long");
    expect(container.querySelector(".field-error")).toBe(slot);
    expect(screen.getByRole("alert").textContent).toContain("Too long");
    expect(screen.getByLabelText("Name").getAttribute("aria-describedby")).toBe(slot!.id);
  });

  it("turns autocomplete off unless told otherwise", () => {
    render(() => (
      <>
        <Field label="Name" />
        <Field label="Password" type="password" autocomplete="new-password" />
      </>
    ));
    expect(screen.getByLabelText("Name").getAttribute("autocomplete")).toBe("off");
    expect(screen.getByLabelText("Password").getAttribute("autocomplete")).toBe("new-password");
  });
});

describe("Select", () => {
  it("is labelled and shows its options", () => {
    render(() => (
      <Select
        label="Household"
        value="2"
        options={[
          { value: "1", label: "Home" },
          { value: "2", label: "Grandma" },
        ]}
        onChange={() => {}}
      />
    ));
    const select = screen.getByLabelText("Household") as HTMLSelectElement;
    expect(select.value).toBe("2");
    expect(select.options).toHaveLength(2);
  });

  it("reserves the error line and turns autocomplete off", () => {
    const { container } = render(() => <Select label="Household" value="1" options={[{ value: "1", label: "Home" }]} onChange={() => {}} />);
    expect(container.querySelector(".field-error")).not.toBeNull();
    expect(screen.getByLabelText("Household").getAttribute("autocomplete")).toBe("off");
  });
});

describe("Field with an action", () => {
  it("puts the button in one row with the input (an input group), the error line below both", () => {
    const { container } = render(() => <Field label="Link" value="https://x" readOnly action={<button type="button">Copy</button>} />);
    const group = container.querySelector(".input-group")!;
    expect(group).not.toBeNull();
    expect(group.contains(screen.getByLabelText("Link"))).toBe(true);
    expect(group.contains(screen.getByRole("button", { name: "Copy" }))).toBe(true);
    expect(group.nextElementSibling?.classList.contains("field-error")).toBe(true);
  });

  it("has no group without an action", () => {
    const { container } = render(() => <Field label="Name" value="x" />);
    expect(container.querySelector(".input-group")).toBeNull();
  });
});
