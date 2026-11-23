import { cleanup, render, screen } from "@solidjs/testing-library";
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
});
