import { Route, Router } from "@solidjs/router";
import { cleanup, fireEvent, render, screen, waitFor } from "@solidjs/testing-library";
import { createSignal } from "solid-js";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Settings } from "./api/types";
import SaveBar from "./components/SaveBar";
import { forgetSettings } from "./settings";
import { createSettingsForm, savedNoticeMs } from "./settingsForm";

const server = { serverName: "Home" } as Settings;
let puts: unknown[];

beforeEach(() => {
  puts = [];
  forgetSettings();
  vi.stubGlobal("fetch", async (_url: string, init: RequestInit) => {
    if (init.method === "PUT") {
      const body = JSON.parse(init.body as string);
      puts.push(body);
      return new Response(JSON.stringify({ ...server, ...body }), { status: 200, headers: { "Content-Type": "application/json" } });
    }
    return new Response(JSON.stringify(server), { status: 200, headers: { "Content-Type": "application/json" } });
  });
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.useRealTimers();
  forgetSettings();
});

function page(invalid = false) {
  const [name, setName] = createSignal("");
  const fill = vi.fn((s: Settings) => setName(s.serverName));
  function Page() {
    const form = createSettingsForm<{ serverName?: string }>({
      fill,
      changes: (s) => (invalid ? undefined : name() !== s.serverName ? { serverName: name() } : {}),
    });
    return (
      <form onSubmit={(e) => void form.submit(e)}>
        <input aria-label="name" value={name()} onInput={(e) => setName(e.currentTarget.value)} />
        <SaveBar form={form} />
        <button type="button" onClick={() => form.discard()}>
          reset
        </button>
      </form>
    );
  }
  render(() => <Router><Route path="*" component={Page} /></Router>);
  return { fill, name };
}

const input = () => screen.getByLabelText("name") as HTMLInputElement;

describe("createSettingsForm", () => {
  it("loads the settings into the inputs", async () => {
    const { fill } = page();
    await waitFor(() => expect(input().value).toBe("Home"));
    expect(fill).toHaveBeenCalledWith(server);
    expect(screen.queryByRole("region")).toBeNull();
  });

  it("is dirty on a change, saves only the changes, then shows and clears the notice", async () => {
    page();
    await waitFor(() => expect(input().value).toBe("Home"));
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    fireEvent.input(input(), { target: { value: "Den" } });
    expect(await screen.findByText("You have unsaved changes")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Settings saved.")).toBeTruthy();
    expect(puts).toEqual([{ serverName: "Den" }]);
    vi.advanceTimersByTime(savedNoticeMs);
    await waitFor(() => expect(screen.queryByText("Settings saved.")).toBeNull());
  });

  it("sends nothing when the input is invalid", async () => {
    page(true);
    await waitFor(() => expect(input().value).toBe("Home"));
    fireEvent.input(input(), { target: { value: "Den" } });
    fireEvent.submit(input().form!);
    await Promise.resolve();
    expect(puts).toEqual([]);
  });

  it("discard fills the inputs with the saved settings", async () => {
    const { fill } = page();
    await waitFor(() => expect(input().value).toBe("Home"));
    fireEvent.input(input(), { target: { value: "Den" } });
    fireEvent.click(screen.getByRole("button", { name: "reset" }));
    expect(input().value).toBe("Home");
    expect(fill).toHaveBeenLastCalledWith(server);
  });
});
