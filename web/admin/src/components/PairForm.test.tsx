import { cleanup, render, screen, waitFor } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Device } from "../api/types";
import PairForm from "./PairForm";

type Reply = [number, unknown?];

let routes: Record<string, () => Reply | Promise<Reply>>;
let calls: string[];

const tv: Device = { id: 9, name: "Philips", householdId: 1, lockedProfileId: null, createdAt: "2026-11-23T10:00:00Z", lastSeen: "2026-11-23T10:00:00Z", capabilities: null, activeFailures: 0, lastFailedAt: null, pairedBy: null };

beforeEach(() => {
  calls = [];
  routes = {
    "GET /households": () => [200, [{ id: 1, name: "Home", profileCount: 0, deviceCount: 0 }]],
    "GET /devices": () => [200, []],
  };
  vi.stubGlobal("fetch", async (url: string, init: RequestInit) => {
    const key = `${init.method ?? "GET"} ${url.replace("/admin/api/v1", "")}`;
    calls.push(key);
    const handler = routes[key];
    const [status, data] = handler ? await handler() : [404, { error: "not found", code: "not_found" }];
    return new Response(JSON.stringify(data), { status });
  });
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

async function enterCode(user: ReturnType<typeof userEvent.setup>) {
  await waitFor(() => expect(calls).toContain("GET /households"));
  screen.getByLabelText("Character 1 of 6").focus();
  await user.paste("K7PM4X");
}

describe("PairForm", () => {
  it("shows household errors at the code when there is no household select", async () => {
    routes["POST /devices/claim"] = () => [400, { error: "household required", code: "household_required" }];
    const user = userEvent.setup();
    render(() => <PairForm onPaired={() => {}} />);
    await enterCode(user);
    await user.click(screen.getByRole("button", { name: "Pair" }));
    expect(await screen.findByText("Choose a household.")).toBeTruthy();
    expect(screen.queryByLabelText("Household")).toBeNull();
  });

  it("reserves the error line under the code", async () => {
    const { container } = render(() => <PairForm onPaired={() => {}} />);
    await waitFor(() => expect(calls).toContain("GET /households"));
    expect(container.querySelector(".pair-form .field-error")).not.toBeNull();
  });

  it("does nothing more once unmounted while claiming", async () => {
    let answer!: (r: Reply) => void;
    routes["POST /devices/claim"] = () => new Promise<Reply>((resolve) => (answer = resolve));
    const onPaired = vi.fn();
    const user = userEvent.setup();
    const { unmount } = render(() => <PairForm onPaired={onPaired} />);
    await enterCode(user);
    await user.click(screen.getByRole("button", { name: "Pair" }));
    await waitFor(() => expect(calls).toContain("POST /devices/claim"));
    unmount();
    routes["GET /devices"] = () => [200, [tv]];
    const before = calls.length;
    answer([200, { source: "local" }]);
    await new Promise((r) => setTimeout(r, 50));
    expect(calls.length).toBe(before);
    expect(onPaired).not.toHaveBeenCalled();
  });
});
