import { cleanup, render, screen } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { KeyValueStore } from "@yomiwatch/sdk/storage";
import { SessionContext, type WebSession } from "../state/session";
import { InstallSheet } from "./InstallSheet";
import type { InstallEnv } from "./install";

afterEach(cleanup);

function memoryStore(): KeyValueStore & { data: Map<string, string> } {
  const data = new Map<string, string>();
  return { data, get: (k) => data.get(k) ?? null, set: (k, v) => void data.set(k, v), remove: (k) => void data.delete(k) };
}

const env = (o: Partial<InstallEnv> = {}): InstallEnv => ({
  phone: true,
  standalone: false,
  ios: true,
  canPrompt: false,
  now: 1_800_000_000_000,
  hiddenUntil: null,
  done: false,
  ...o,
});

function setup(fresh: boolean, e: InstallEnv, prompt: (() => Promise<void>) | null = null) {
  let pending = fresh;
  const consume = vi.fn(() => {
    const was = pending;
    pending = false;
    return was;
  });
  const session = { status: () => "ready", consumeFreshLogin: consume } as unknown as WebSession;
  const store = memoryStore();
  render(() => (
    <SessionContext.Provider value={session}>
      <InstallSheet env={() => e} store={store} prompt={() => prompt} />
    </SessionContext.Provider>
  ));
  return { store, consume };
}

describe("InstallSheet", () => {
  it("shows after a fresh login on a phone and not after a reload", () => {
    setup(true, env());
    expect(screen.getByRole("dialog", { name: "Put Yomi on your home screen" })).toBeTruthy();
    expect(screen.getByText("Add to Home Screen")).toBeTruthy();
    cleanup();
    setup(false, env());
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("consumes the fresh login even when it decides not to show", () => {
    const { consume } = setup(true, env({ phone: false }));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(consume).toHaveBeenCalledTimes(1);
  });

  it('"Install" calls the saved prompt', async () => {
    const prompt = vi.fn(async () => undefined);
    setup(true, env({ ios: false, canPrompt: true }), prompt);
    expect(screen.queryByText("Add to Home Screen")).toBeNull();
    await userEvent.click(screen.getByRole("button", { name: "Install" }));
    expect(prompt).toHaveBeenCalledTimes(1);
  });

  it('"Not now" hides it for 30 days and "Got it" for good', async () => {
    const a = setup(true, env());
    await userEvent.click(screen.getByRole("button", { name: "Not now" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(a.store.get("installHintUntil")).toBe(String(1_800_000_000_000 + 30 * 24 * 3600 * 1000));
    cleanup();
    const b = setup(true, env());
    await userEvent.click(screen.getByRole("button", { name: "Got it" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(b.store.get("installHint")).toBe("done");
  });

  it("focuses the primary button, keeps Tab inside and closes on Escape like Not now", async () => {
    const user = userEvent.setup();
    const outside = document.createElement("button");
    document.body.append(outside);
    const { store } = setup(true, env());
    const gotIt = screen.getByRole("button", { name: "Got it" });
    const notNow = screen.getByRole("button", { name: "Not now" });
    expect(document.activeElement).toBe(gotIt);
    await user.tab();
    expect(document.activeElement).toBe(notNow);
    await user.tab();
    expect(document.activeElement).toBe(gotIt);
    await user.tab({ shift: true });
    expect(document.activeElement).toBe(notNow);
    await user.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(store.get("installHintUntil")).toBe(String(1_800_000_000_000 + 30 * 24 * 3600 * 1000));
    outside.remove();
  });
});
