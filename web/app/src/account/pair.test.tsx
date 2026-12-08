import { cleanup, render, screen, waitFor, within } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Profile } from "@yomiwatch/sdk/api/types";
import type { WebDevice } from "../api/types";
import { anna, bob, json, mountApp, type Call, type Handler } from "../browse/test-server";
import { SessionContext, type WebSession } from "../state/session";
import { PairCard } from "./PairCard";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

function device(id: number, over: Partial<WebDevice> = {}): WebDevice {
  return {
    id,
    name: `Device ${id}`,
    kind: "tv",
    lockedProfileId: null,
    lockedProfileName: null,
    lastSeen: new Date().toISOString(),
    current: false,
    username: null,
    canRemove: true,
    canLock: false,
    ...over,
  };
}

const living = device(1, { name: "Philips OLED living room" });
const tom: Profile = { id: 3, name: "Tom", color: "blue", hasPin: true };

/** Answers devices from `list()` and records calls; `extra` answers the rest. */
function server(list: () => WebDevice[], extra: Handler = () => undefined) {
  const calls: Call[] = [];
  const handler: Handler = (call) => {
    calls.push(call);
    if (call.path === "/api/v1/web/devices" && call.method === "GET") return { devices: list() };
    return extra(call);
  };
  return { calls, handler };
}

const boxes = () => within(screen.getByRole("group", { name: "Pairing code" })).getAllByRole("textbox") as HTMLInputElement[];
const codeValue = () => boxes().map((b) => b.value).join("");
const stored = { stored: anna, profiles: [anna, bob] };

describe("pair a TV", () => {
  it("prefills the code from /pair and says it came from the QR", async () => {
    mountApp("/pair?code=k7mq2f", server(() => [living]).handler, stored);
    await screen.findByRole("heading", { name: "Pair a TV" });
    await waitFor(() => expect(codeValue()).toBe("K7MQ2F"));
    expect(screen.getByText("New TV")).toBeTruthy();
    expect(screen.getByText("Code taken from the QR code")).toBeTruthy();
    expect(window.location.pathname).toBe("/web/account/devices");
    // The code leaves the address bar once it is in the boxes.
    await waitFor(() => expect(window.location.search).toBe(""));
    expect((screen.getByRole("button", { name: "Pair" }) as HTMLButtonElement).disabled).toBe(false);
  });

  it("/pair without a valid code goes to the devices with empty boxes", async () => {
    mountApp("/pair?code=nope", server(() => [living]).handler, stored);
    await screen.findByRole("heading", { name: "Pair a TV" });
    expect(window.location.pathname).toBe("/web/account/devices");
    expect(codeValue()).toBe("");
    expect(screen.queryByText("New TV")).toBeNull();
    expect((screen.getByRole("button", { name: "Pair" }) as HTMLButtonElement).disabled).toBe(true);
  });

  it("pastes a dashed code or a Connect URL into the six boxes", async () => {
    const user = userEvent.setup();
    mountApp("/account/devices", server(() => [living]).handler, stored);
    await screen.findByRole("heading", { name: "Pair a TV" });
    expect(boxes()).toHaveLength(6);
    const pair = screen.getByRole("button", { name: "Pair" }) as HTMLButtonElement;
    expect(pair.disabled).toBe(true);

    await user.click(boxes()[0]);
    await user.paste("k7m-q2f");
    expect(codeValue()).toBe("K7MQ2F");
    expect(pair.disabled).toBe(false);

    await user.click(boxes()[3]);
    await user.paste("https://connect.yomi.watch/p/ABC234");
    expect(codeValue()).toBe("ABC234");

    // Typing fills box by box; a letter outside the alphabet (O) is skipped.
    for (const b of boxes()) {
      await user.clear(b);
    }
    expect(pair.disabled).toBe(true);
    await user.click(boxes()[0]);
    await user.keyboard("k7oM");
    expect(codeValue()).toBe("K7M");
    await user.keyboard("{Backspace}");
    expect(codeValue()).toBe("K7");
  });

  it("a household user sees no line about where the TV goes", async () => {
    mountApp("/account/devices", server(() => []).handler, { ...stored, householdName: "Family Jansen" });
    await screen.findByRole("button", { name: "Pair" });
    expect(screen.queryByText(/joins the household/)).toBeNull();
    expect(document.querySelector(".pair-target")).toBeNull();
  });

  it("a profile-only user sees the lock and the PIN sentence", async () => {
    mountApp("/account/devices", server(() => []).handler, { stored: tom, profiles: [tom], ownProfile: tom });
    const line = await screen.findByText(/This TV will be locked to your profile/);
    expect(line.textContent).toBe("This TV will be locked to your profile Tom. It asks for your PIN when it starts.");
    cleanup();

    const noPin = { ...tom, hasPin: false };
    mountApp("/account/devices", server(() => []).handler, { stored: noPin, profiles: [noPin], ownProfile: noPin });
    const line2 = await screen.findByText(/This TV will be locked to your profile/);
    expect(line2.textContent).toBe("This TV will be locked to your profile Tom.");
  });

  it("pairs and shows the new TV", async () => {
    const user = userEvent.setup();
    let claimed = false;
    const fresh = device(5, { name: "Philips tv" });
    const s = server(
      () => (claimed ? [living, fresh] : [living]),
      (c) => {
        if (c.path === "/api/v1/web/devices/claim" && c.method === "POST") {
          claimed = true;
          return { source: "local" };
        }
        return undefined;
      },
    );
    mountApp("/account/devices?code=K7MQ2F&qr=1", s.handler, stored);
    await waitFor(() => expect(codeValue()).toBe("K7MQ2F"));
    await user.click(screen.getByRole("button", { name: "Pair" }));
    expect((await screen.findByRole("status")).textContent).toContain("The TV is paired. It will start Yomi in a moment.");
    expect(s.calls.find((c) => c.path === "/api/v1/web/devices/claim")?.body).toEqual({ code: "K7MQ2F" });
    expect(s.calls.some((c) => c.path === "/api/v1/web/me/confirm-password")).toBe(false);
    expect(screen.queryByRole("dialog")).toBeNull();
    const row = (await screen.findByText("Philips tv")).closest("li") as HTMLElement;
    await waitFor(() => expect(row.textContent).toContain("Paired"));
    expect(screen.getByText("Philips OLED living room").closest("li")?.textContent).not.toContain("Paired");
  });

  it("warns to pair only a TV in front of you, typed or from the QR", async () => {
    mountApp("/account/devices", server(() => [living]).handler, stored);
    expect(await screen.findByText("Only pair a TV that is in front of you right now.")).toBeTruthy();
    cleanup();
    mountApp("/pair?code=k7mq2f", server(() => [living]).handler, stored);
    await waitFor(() => expect(codeValue()).toBe("K7MQ2F"));
    expect(screen.getByText("Only pair a TV that is in front of you right now.")).toBeTruthy();
  });

  it("marks no row when the claim finishes before the list ever loaded", async () => {
    const user = userEvent.setup();
    let release!: () => void;
    const loaded = new Promise<void>((r) => (release = r));
    const fresh = device(5, { name: "Philips tv" });
    const s = server(
      () => [living, fresh],
      (c) => {
        if (c.path === "/api/v1/web/devices/claim" && c.method === "POST") return { source: "local" };
        return undefined;
      },
    );
    const handler: Handler = async (c) => {
      if (c.path === "/api/v1/web/devices" && c.method === "GET") await loaded;
      return s.handler(c);
    };
    mountApp("/account/devices?code=K7MQ2F", handler, stored);
    await waitFor(() => expect(codeValue()).toBe("K7MQ2F"));
    await user.click(screen.getByRole("button", { name: "Pair" }));
    await waitFor(() => expect(document.querySelector(".pair-done")).not.toBeNull());
    release();
    const old = (await screen.findByText("Philips OLED living room")).closest("li") as HTMLElement;
    await screen.findByText("Philips tv");
    await new Promise((r) => setTimeout(r, 50));
    expect(old.textContent).not.toContain("Paired");
    expect(screen.getByText("Philips tv").closest("li")?.textContent).not.toContain("Paired");
  });

  it("a user unpairs a TV they paired", async () => {
    const user = userEvent.setup();
    let gone = false;
    const s = server(
      () => (gone ? [] : [living]),
      (c) => {
        if (c.method === "DELETE" && c.path === "/api/v1/web/devices/1") {
          gone = true;
          return json(204, null);
        }
        return undefined;
      },
    );
    mountApp("/account/devices", s.handler, stored);
    await user.click(await screen.findByRole("button", { name: "Unpair Philips OLED living room" }));
    const dialog = await screen.findByRole("dialog");
    expect(dialog.textContent).toContain("Unpair Philips OLED living room? The TV then shows a code again.");
    expect(screen.queryByRole("combobox")).toBeNull();
    await user.click(within(dialog).getByRole("button", { name: "Unpair" }));
    await waitFor(() => expect(screen.queryByText("Philips OLED living room")).toBeNull());
    expect(s.calls.some((c) => c.method === "DELETE" && c.path === "/api/v1/web/devices/1")).toBe(true);
    expect(s.calls.some((c) => c.path === "/api/v1/web/me/confirm-password")).toBe(false);
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("shows the code errors in place", async () => {
    const user = userEvent.setup();
    const s = server(
      () => [living],
      (c) => (c.path === "/api/v1/web/devices/claim" ? json(404, { code: "pairing_code_unknown" }) : undefined),
    );
    mountApp("/account/devices?code=K7MQ2F", s.handler, stored);
    await waitFor(() => expect(codeValue()).toBe("K7MQ2F"));
    await user.click(screen.getByRole("button", { name: "Pair" }));
    expect((await screen.findByRole("alert")).textContent).toContain("We don't know this code. Check the code on your TV");
    expect(codeValue()).toBe("K7MQ2F");
    expect(screen.getByRole("heading", { name: "Pair a TV" })).toBeTruthy();
  });

  it("a 429 stays on the card", async () => {
    const user = userEvent.setup();
    const s = server(
      () => [living],
      (c) => (c.path === "/api/v1/web/devices/claim" ? json(429, { code: "rate_limited" }) : undefined),
    );
    mountApp("/account/devices?code=K7MQ2F", s.handler, stored);
    await waitFor(() => expect(codeValue()).toBe("K7MQ2F"));
    await user.click(screen.getByRole("button", { name: "Pair" }));
    expect((await screen.findByRole("alert")).textContent).toContain("Too many attempts");
    expect(window.location.pathname).toBe("/web/account/devices");
  });

  it("signed out, /pair?code= returns to the card after sign-in", async () => {
    const user = userEvent.setup();
    mountApp("/pair?code=K7MQ2F", server(() => [living]).handler, { profiles: [anna, bob], signedOut: true });
    await waitFor(() => expect(window.location.pathname).toBe("/web/login"));
    await user.type(await screen.findByLabelText("Username"), "family");
    await user.type(screen.getByLabelText("Password"), "secret12");
    await user.click(screen.getByRole("button", { name: "Sign in" }));
    await screen.findByRole("heading", { name: "Pair a TV" });
    expect(window.location.pathname).toBe("/web/account/devices");
    await waitFor(() => expect(codeValue()).toBe("K7MQ2F"));
    expect(screen.getByText("Code taken from the QR code")).toBeTruthy();
  });

  it("shows the scan button only when a scanner is offered and the camera exists", async () => {
    mountApp("/account/devices", server(() => []).handler, stored);
    await screen.findByRole("heading", { name: "Pair a TV" });
    // Devices offers no scanner yet (Task 9).
    expect(screen.queryByRole("button", { name: "Scan QR code" })).toBeNull();
    cleanup();

    const session = { me: () => null, web: {}, handleAuthError: () => false } as unknown as WebSession;
    const onScan = vi.fn();
    const card = () =>
      render(() => (
        <SessionContext.Provider value={session}>
          <PairCard onPaired={() => {}} onScan={onScan} />
        </SessionContext.Provider>
      ));
    vi.stubGlobal("navigator", { ...navigator, mediaDevices: undefined });
    card();
    expect(screen.queryByRole("button", { name: "Scan QR code" })).toBeNull();
    cleanup();

    vi.stubGlobal("navigator", { ...navigator, mediaDevices: { getUserMedia: async () => ({}) } });
    card();
    await userEvent.setup().click(screen.getByRole("button", { name: "Scan QR code" }));
    expect(onScan).toHaveBeenCalledTimes(1);
  });
});
