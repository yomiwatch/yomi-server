import { Route, Router } from "@solidjs/router";
import { cleanup, fireEvent, render, screen, waitFor } from "@solidjs/testing-library";
import { createSignal } from "solid-js";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Settings } from "./api/types";
import SaveBar from "./components/SaveBar";
import { forgetSettings } from "./settings";
import type { ExtraInput, SettingsForm } from "./settingsForm";
import { createSettingsForm, savedNoticeMs } from "./settingsForm";

const server = { serverName: "Home" } as Settings;
let puts: unknown[];
let putStatus: number;

beforeEach(() => {
  puts = [];
  putStatus = 200;
  forgetSettings();
  vi.stubGlobal("fetch", async (_url: string, init: RequestInit) => {
    if (init.method === "PUT") {
      const body = JSON.parse(init.body as string);
      puts.push(body);
      if (putStatus !== 200) return new Response(JSON.stringify({ error: "no", code: "invalid_server_name" }), { status: putStatus, headers: { "Content-Type": "application/json" } });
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

interface PageOpts {
  invalid?: boolean;
  block?: boolean;
  extra?: ExtraInput;
}

function page({ invalid = false, block = false, extra }: PageOpts = {}) {
  const hooks = { onInvalid: vi.fn(), onError: vi.fn() };
  let form!: SettingsForm<{ serverName?: string }>;
  const [name, setName] = createSignal("");
  const fill = vi.fn((s: Settings) => setName(s.serverName));
  function Page() {
    form = createSettingsForm<{ serverName?: string }>({
      fill,
      ...hooks,
      check: () => !block,
      extra,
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
  return { fill, name, hooks, form: () => form };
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
    const { hooks } = page({ invalid: true });
    await waitFor(() => expect(input().value).toBe("Home"));
    fireEvent.input(input(), { target: { value: "Den" } });
    fireEvent.submit(input().form!);
    await Promise.resolve();
    expect(puts).toEqual([]);
    expect(hooks.onInvalid).toHaveBeenCalledTimes(1);
  });

  it("does not save while check says no", async () => {
    page({ block: true });
    await waitFor(() => expect(input().value).toBe("Home"));
    fireEvent.input(input(), { target: { value: "Den" } });
    fireEvent.submit(input().form!);
    await Promise.resolve();
    expect(puts).toEqual([]);
    expect(screen.queryByText("Settings saved.")).toBeNull();
  });

  it("shows Saved without a PUT when nothing changed", async () => {
    page();
    await waitFor(() => expect(input().value).toBe("Home"));
    fireEvent.submit(input().form!);
    expect(await screen.findByText("Settings saved.")).toBeTruthy();
    expect(puts).toEqual([]);
  });

  it("calls onError after a failed save and shows no notice", async () => {
    const { hooks } = page();
    await waitFor(() => expect(input().value).toBe("Home"));
    putStatus = 400;
    fireEvent.input(input(), { target: { value: "Den" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(hooks.onError).toHaveBeenCalledTimes(1));
    expect(hooks.onError.mock.calls[0][0].code).toBe("invalid_server_name");
    expect(screen.queryByText("Settings saved.")).toBeNull();
  });

  it("saveChanges saves given changes and shows Saved", async () => {
    const { form } = page();
    await waitFor(() => expect(input().value).toBe("Home"));
    await form().saveChanges({ serverName: "Villa" });
    expect(puts).toEqual([{ serverName: "Villa" }]);
    expect(await screen.findByText("Settings saved.")).toBeTruthy();
  });

  it("discard fills the inputs with the saved settings", async () => {
    const { fill } = page();
    await waitFor(() => expect(input().value).toBe("Home"));
    fireEvent.input(input(), { target: { value: "Den" } });
    fireEvent.click(screen.getByRole("button", { name: "reset" }));
    expect(input().value).toBe("Home");
    expect(fill).toHaveBeenLastCalledWith(server);
  });

  it("saves extra input with the same Save, after the settings, and not after a failure", async () => {
    const [other, setOther] = createSignal(false);
    const order: string[] = [];
    const extra = {
      dirty: other,
      save: vi.fn(async () => {
        order.push(`extra ${puts.length}`);
        setOther(false);
      }),
      discard: vi.fn(() => setOther(false)),
    };
    page({ extra });
    await waitFor(() => expect(input().value).toBe("Home"));
    setOther(true);
    expect(await screen.findByText("You have unsaved changes")).toBeTruthy();
    // Only the extra input changed: no PUT /settings.
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Settings saved.")).toBeTruthy();
    expect(puts).toEqual([]);
    expect(order).toEqual(["extra 0"]);
    // Both: the settings first.
    setOther(true);
    fireEvent.input(input(), { target: { value: "Den" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(order).toEqual(["extra 0", "extra 1"]));
    // A failed PUT /settings: the extra input is not sent.
    putStatus = 400;
    setOther(true);
    fireEvent.input(input(), { target: { value: "Villa" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(puts).toHaveLength(2));
    await waitFor(() => expect(screen.getByRole("button", { name: "Save" }).getAttribute("aria-busy")).toBeNull());
    expect(extra.save).toHaveBeenCalledTimes(2);
    // Discard puts the extra input back too.
    fireEvent.click(screen.getByRole("button", { name: "Discard" }));
    expect(extra.discard).toHaveBeenCalledTimes(1);
  });

  it("fill takes settings the page saved by itself as the saved ones", async () => {
    const { form } = page();
    await waitFor(() => expect(input().value).toBe("Home"));
    form().fill({ ...server, serverName: "Villa" });
    expect(input().value).toBe("Villa");
    expect(form().settings()?.serverName).toBe("Villa");
    expect(form().dirty()).toBe(false);
  });
});
