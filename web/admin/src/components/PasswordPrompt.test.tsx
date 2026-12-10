import { fireEvent, render, screen, waitFor } from "@solidjs/testing-library";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ApiError } from "../api/client";
import PasswordPrompt, { askPassword } from "./PasswordPrompt";

afterEach(() => vi.restoreAllMocks());

describe("PasswordPrompt", () => {
  it("confirms the password, says so when it is wrong, and resolves true", async () => {
    render(() => <PasswordPrompt />);
    const confirm = vi
      .fn<(password: string) => Promise<void>>()
      .mockRejectedValueOnce(new ApiError(401, "invalid_credentials", "the password is incorrect"))
      .mockResolvedValueOnce(undefined);
    const result = askPassword(confirm);
    // A second request waits for the same dialog.
    const second = askPassword(confirm);
    const field = await screen.findByLabelText("Password");
    fireEvent.input(field, { target: { value: "wrong" } });
    fireEvent.click(screen.getByRole("button", { name: "Confirm" }));
    expect(await screen.findByText("That password is not correct.")).toBeTruthy();
    fireEvent.input(field, { target: { value: "secret" } });
    fireEvent.click(screen.getByRole("button", { name: "Confirm" }));
    expect(await result).toBe(true);
    expect(await second).toBe(true);
    expect(confirm).toHaveBeenLastCalledWith("secret");
    await waitFor(() => expect(screen.queryByLabelText("Password")).toBeNull());
  });

  it("resolves false when cancelled", async () => {
    render(() => <PasswordPrompt />);
    const result = askPassword(() => Promise.resolve());
    fireEvent.click(await screen.findByRole("button", { name: "Cancel" }));
    expect(await result).toBe(false);
  });
});
