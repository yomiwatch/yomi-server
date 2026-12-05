import { cleanup, fireEvent, render, screen } from "@solidjs/testing-library";
import { afterEach, describe, expect, it, vi } from "vitest";
import MenuButton from "./MenuButton";

afterEach(cleanup);

function setup(disabledFirst = false) {
  const profile = vi.fn();
  const household = vi.fn();
  render(() => (
    <div>
      <MenuButton
        label="Add"
        items={[
          { label: "Profile", onSelect: profile, disabled: disabledFirst },
          { label: "Household", onSelect: household },
        ]}
      />
      <p>Outside</p>
    </div>
  ));
  const button = screen.getByRole("button", { name: "Add" });
  const items = () => screen.getAllByRole("menuitem");
  return { profile, household, button, items };
}

describe("MenuButton", () => {
  it("is a closed menu button at first", () => {
    const { button } = setup();
    expect(button.getAttribute("aria-haspopup")).toBe("menu");
    expect(button.getAttribute("aria-expanded")).toBe("false");
    expect(screen.queryByRole("menu")).toBeNull();
  });

  it("opens on a click with the focus on the first item, labelled by the button", () => {
    const { button, items } = setup();
    fireEvent.click(button);
    expect(button.getAttribute("aria-expanded")).toBe("true");
    const menu = screen.getByRole("menu", { name: "Add" });
    expect(button.getAttribute("aria-controls")).toBe(menu.id);
    expect(items().map((i) => i.textContent)).toEqual(["Profile", "Household"]);
    expect(document.activeElement).toBe(items()[0]);
  });

  it("opens with ArrowDown on the first item and ArrowUp on the last", () => {
    const { button, items } = setup();
    fireEvent.keyDown(button, { key: "ArrowDown" });
    expect(document.activeElement).toBe(items()[0]);
    fireEvent.keyDown(items()[0], { key: "Escape" });
    fireEvent.keyDown(button, { key: "ArrowUp" });
    expect(document.activeElement).toBe(items()[1]);
  });

  it("moves between the items with the arrow keys, Home and End, wrapping around", () => {
    const { button, items } = setup();
    fireEvent.click(button);
    fireEvent.keyDown(items()[0], { key: "ArrowDown" });
    expect(document.activeElement).toBe(items()[1]);
    fireEvent.keyDown(items()[1], { key: "ArrowDown" });
    expect(document.activeElement).toBe(items()[0]);
    fireEvent.keyDown(items()[0], { key: "ArrowUp" });
    expect(document.activeElement).toBe(items()[1]);
    fireEvent.keyDown(items()[1], { key: "Home" });
    expect(document.activeElement).toBe(items()[0]);
    fireEvent.keyDown(items()[0], { key: "End" });
    expect(document.activeElement).toBe(items()[1]);
  });

  it("closes on Escape and gives the focus back to the button", () => {
    const { button, items } = setup();
    fireEvent.click(button);
    fireEvent.keyDown(items()[1], { key: "Escape" });
    expect(screen.queryByRole("menu")).toBeNull();
    expect(button.getAttribute("aria-expanded")).toBe("false");
    expect(document.activeElement).toBe(button);
  });

  it("closes on a click outside and gives the focus back to the button", () => {
    const { button } = setup();
    fireEvent.click(button);
    fireEvent.click(screen.getByText("Outside"));
    expect(screen.queryByRole("menu")).toBeNull();
    expect(document.activeElement).toBe(button);
  });

  it("closes when the button is clicked again", () => {
    const { button } = setup();
    fireEvent.click(button);
    fireEvent.click(button);
    expect(screen.queryByRole("menu")).toBeNull();
  });

  it("runs the chosen item after closing, with the focus on the button", () => {
    const { button, items, profile, household } = setup();
    fireEvent.click(button);
    fireEvent.click(items()[1]);
    expect(household).toHaveBeenCalledTimes(1);
    expect(profile).not.toHaveBeenCalled();
    expect(screen.queryByRole("menu")).toBeNull();
    expect(document.activeElement).toBe(button);
  });

  it("chooses with Enter on an item (a button)", () => {
    const { button, items, profile } = setup();
    fireEvent.keyDown(button, { key: "ArrowDown" });
    // A native button turns Enter into a click.
    fireEvent.click(items()[0]);
    expect(profile).toHaveBeenCalledTimes(1);
  });

  it("keeps a disabled item reachable but does not run it", () => {
    const { button, items, profile } = setup(true);
    fireEvent.click(button);
    expect(items()[0].getAttribute("aria-disabled")).toBe("true");
    fireEvent.click(items()[0]);
    expect(profile).not.toHaveBeenCalled();
    expect(screen.getByRole("menu")).toBeTruthy();
  });

  it("closes on Tab without taking the focus back", () => {
    const { button, items } = setup();
    fireEvent.click(button);
    fireEvent.keyDown(items()[0], { key: "Tab" });
    expect(screen.queryByRole("menu")).toBeNull();
  });

  it("shows only the icon and uses ariaLabel", () => {
    render(() => <MenuButton label="Options" icon="more" ariaLabel="Options for Dune" items={[{ label: "Edit", onSelect: () => {} }]} />);
    const button = screen.getByRole("button", { name: "Options for Dune" });
    expect(button.textContent).toBe("");
    expect(button.querySelector(".menu-button-chevron")).toBeNull();
    fireEvent.click(button);
    expect(screen.getByRole("menu")).toBeTruthy();
  });
});
