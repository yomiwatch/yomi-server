import { fireEvent, screen, waitFor, within } from "@solidjs/testing-library";
import { afterEach, describe, expect, it, vi } from "vitest";
import { nav } from "../../webApp";
import { baseSettings, open, srv, status, useFakeServer } from "./testServer";

useFakeServer();

function start() {
  open("settings/network");
}

async function loaded(): Promise<HTMLInputElement> {
  return (await screen.findByRole("radio", { name: /Automatic via Yomi Connect/ })) as HTMLInputElement;
}

describe("Network", () => {
  it("loads the settings", async () => {
    start();
    expect((await loaded()).checked).toBe(true);
    expect(screen.getByRole("heading", { level: 1, name: "Network" })).toBeTruthy();
    expect(await screen.findByText("abc.yomi.direct")).toBeTruthy();
    expect(screen.getByText("Connected")).toBeTruthy();
    // Nothing changed: no save bar.
    expect(screen.queryByRole("button", { name: "Save" })).toBeNull();
    expect(screen.queryByText("You have unsaved changes")).toBeNull();
    expect(screen.queryByRole("button", { name: "Save address" })).toBeNull();
  });

  it("does not nest field wrappers", async () => {
    start();
    await loaded();
    fireEvent.click(screen.getByRole("radio", { name: /Own address/ }));
    expect(document.querySelector(".field .field")).toBeNull();
  });

  it("shows invalid_custom_url translated with the server's reason", async () => {
    srv.routes["PUT /settings"] = () => [400, { error: "custom URL is invalid: must use https", code: "invalid_custom_url" }];
    start();
    await loaded();
    fireEvent.click(screen.getByRole("radio", { name: /Own address/ }));
    fireEvent.input(screen.getByLabelText("HTTPS address"), { target: { value: "http://media.example.com" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("This address isn't valid.")).toBeTruthy();
    expect(screen.getByText("custom URL is invalid: must use https")).toBeTruthy();
    expect(screen.getByLabelText("HTTPS address").getAttribute("aria-invalid")).toBe("true");
    expect(srv.bodies["PUT /settings"]).toEqual({ addressMode: "custom", customUrl: "http://media.example.com" });
    // Still unsaved: the bar stays.
    expect(screen.getByText("You have unsaved changes")).toBeTruthy();
  });

  it("saves an own address with the one Save", async () => {
    start();
    await loaded();
    fireEvent.click(screen.getByRole("radio", { name: /Own address/ }));
    fireEvent.input(screen.getByLabelText("HTTPS address"), { target: { value: " https://media.example.com " } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() =>
      expect(srv.bodies["PUT /settings"]).toEqual({ addressMode: "custom", customUrl: "https://media.example.com" }),
    );
    expect(await screen.findByText("Settings saved.")).toBeTruthy();
    expect(screen.queryByText("Takes effect after a restart of the server.")).toBeNull();
    expect((screen.getByRole("radio", { name: /Own address/ }) as HTMLInputElement).checked).toBe(true);
  });

  it("sends only the address mode when switching to Automatic", async () => {
    srv.settings = { ...baseSettings, addressMode: "custom", customUrl: "https://tv.example.com", customUrlEffective: "https://tv.example.com", customUrlSource: "setting" };
    start();
    await loaded();
    expect((screen.getByRole("radio", { name: /Own address/ }) as HTMLInputElement).checked).toBe(true);
    fireEvent.click(screen.getByRole("radio", { name: /Automatic via Yomi Connect/ }));
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(srv.bodies["PUT /settings"]).toEqual({ addressMode: "connect" }));
  });

  it("asks before switching to Not set up and goes back on Cancel", async () => {
    start();
    await loaded();
    fireEvent.click(screen.getByRole("radio", { name: /Not set up/ }));
    let dialog = await screen.findByRole("dialog", { name: "Turn off the address?" });
    expect(within(dialog).getByText(/Paired TVs can't connect/)).toBeTruthy();
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect((screen.getByRole("radio", { name: /Automatic via Yomi Connect/ }) as HTMLInputElement).checked).toBe(true);
    expect(screen.queryByText("You have unsaved changes")).toBeNull();

    fireEvent.click(screen.getByRole("radio", { name: /Not set up/ }));
    dialog = await screen.findByRole("dialog", { name: "Turn off the address?" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Turn off" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect((screen.getByRole("radio", { name: /Not set up/ }) as HTMLInputElement).checked).toBe(true);
    expect(srv.calls).not.toContain("PUT /settings");
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(srv.bodies["PUT /settings"]).toEqual({ addressMode: "unset" }));
  });

  it("hides Not set up on a VPS", async () => {
    srv.routes["GET /internet"] = () => [200, { vps: true, available: true, reason: "", enabled: true, adminEnabled: true }];
    start();
    await loaded();
    await waitFor(() => expect(screen.queryByRole("radio", { name: /Not set up/ })).toBeNull());
    expect(screen.getByRole("radio", { name: /Automatic via Yomi Connect/ })).toBeTruthy();
  });

  it("warns on a VPS that a wrong own address makes the admin screen unreachable", async () => {
    srv.routes["GET /internet"] = () => [200, { vps: true, available: true, reason: "", enabled: true, adminEnabled: true }];
    start();
    await loaded();
    await waitFor(() => expect(screen.queryByRole("radio", { name: /Not set up/ })).toBeNull());
    fireEvent.click(screen.getByRole("radio", { name: /Own address/ }));
    fireEvent.input(screen.getByLabelText("HTTPS address"), { target: { value: "https://media.example.com" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    let dialog = await screen.findByRole("dialog", { name: "Use this address?" });
    expect(within(dialog).getByText(/admin screen can no longer be reached/)).toBeTruthy();
    fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(srv.calls).not.toContain("PUT /settings");

    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    dialog = await screen.findByRole("dialog", { name: "Use this address?" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Use this address" }));
    await waitFor(() => expect(srv.bodies["PUT /settings"]).toEqual({ addressMode: "custom", customUrl: "https://media.example.com" }));
    expect(await screen.findByText("Settings saved.")).toBeTruthy();
  });

  it("shows Not set up and sets up an address without asking", async () => {
    srv.settings = { ...baseSettings, addressMode: "unset" };
    srv.routes["GET /status"] = () => [
      200,
      { ...status, connect: { ...status.connect!, state: "not_set_up", registered: false, hostname: "", address: "", certificateExpiresAt: null } },
    ];
    start();
    await loaded();
    expect((screen.getByRole("radio", { name: /Not set up/ }) as HTMLInputElement).checked).toBe(true);
    expect(await screen.findByText("Not set up", { selector: ".settings-status-value" })).toBeTruthy();
    expect(screen.queryByText("Not registered")).toBeNull();
    fireEvent.click(screen.getByRole("radio", { name: /Automatic via Yomi Connect/ }));
    expect(screen.queryByRole("dialog")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(srv.bodies["PUT /settings"]).toEqual({ addressMode: "connect" }));
  });

  it("shows the setup progress while Yomi Connect starts", async () => {
    srv.routes["GET /status"] = () => [
      200,
      { ...status, connect: { ...status.connect!, state: "starting", registered: false, hostname: "", certificateExpiresAt: null } },
    ];
    start();
    await loaded();
    expect(await screen.findByText("Setting up…")).toBeTruthy();
    expect(screen.getByText("Requesting certificate…")).toBeTruthy();
    expect(screen.queryByText("Not registered")).toBeNull();
  });

  it("translates a Yomi Connect error and shows the detail", async () => {
    srv.routes["GET /status"] = () => [
      200,
      { ...status, connect: { ...status.connect!, state: "error", registered: false, lastError: "register_failed", lastErrorDetail: "HTTP 502" } },
    ];
    start();
    await loaded();
    expect(await screen.findByText("Registering with Yomi Connect failed.")).toBeTruthy();
    expect(screen.getByText("HTTP 502")).toBeTruthy();
    expect(screen.getByText("Connection problem")).toBeTruthy();
  });

  it("says the server's clock is wrong, and by how much", async () => {
    srv.routes["GET /status"] = () => [
      200,
      {
        ...status,
        connect: { ...status.connect!, state: "error", lastError: "clock_wrong", lastErrorDetail: "invalid_signature", clockOffsetSeconds: -540 },
      },
    ];
    start();
    await loaded();
    expect(await screen.findByText(/^This server's clock is 9 minutes slow, so Yomi Connect refuses its requests\./)).toBeTruthy();
  });

  it("asks for an address instead of clearing it when Own address is chosen with an empty field", async () => {
    start();
    await loaded();
    fireEvent.click(screen.getByRole("radio", { name: /Own address/ }));
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Enter the HTTPS address, or choose another option.")).toBeTruthy();
    expect(screen.getByLabelText("HTTPS address").getAttribute("aria-invalid")).toBe("true");
    expect(srv.calls).not.toContain("PUT /settings");
  });

  it("refreshes the status after saving the address", async () => {
    start();
    await loaded();
    await waitFor(() => expect(srv.calls).toContain("GET /status"));
    const polls = () => srv.calls.filter((c) => c === "GET /status").length;
    const before = polls();
    fireEvent.click(screen.getByRole("radio", { name: /Own address/ }));
    fireEvent.input(screen.getByLabelText("HTTPS address"), { target: { value: "https://media.example.com" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await screen.findByText("Settings saved.");
    await waitFor(() => expect(polls()).toBe(before + 1));
  });
});

describe("Network custom URL in effect", () => {
  it("shows a custom URL from the environment read-only and never sends the address", async () => {
    srv.settings = { ...baseSettings, addressMode: "custom", customUrlEffective: "https://env.example.org", customUrlSource: "env" };
    srv.routes["GET /status"] = () => [200, { ...status, connect: null }];
    start();
    await loaded();
    expect((screen.getByRole("radio", { name: /Own address/ }) as HTMLInputElement).checked).toBe(true);
    const field = screen.getByLabelText("HTTPS address") as HTMLInputElement;
    expect(field.value).toBe("https://env.example.org");
    expect(field.readOnly).toBe(true);
    expect(screen.getByText("Set with YOMI_CUSTOM_URL in the container settings, or in /etc/yomi/yomi.env for the Linux binary.")).toBeTruthy();
    expect((screen.getByRole("radio", { name: /Automatic via Yomi Connect/ }) as HTMLInputElement).disabled).toBe(true);
    expect((screen.getByRole("radio", { name: /Not set up/ }) as HTMLInputElement).disabled).toBe(true);
    expect(await screen.findByText("Not used (own address)")).toBeTruthy();
    expect(screen.queryByText("You have unsaved changes")).toBeNull();
  });

  it("says a stored address rejected at startup is invalid instead of promising a restart", async () => {
    srv.settings = {
      ...baseSettings,
      addressMode: "custom",
      customUrl: "http://insecure.example.com",
      customUrlEffective: "",
      customUrlSource: "",
      customUrlRejected: true,
    };
    start();
    await loaded();
    const field = screen.getByLabelText("HTTPS address") as HTMLInputElement;
    expect(field.value).toBe("http://insecure.example.com");
    expect(
      screen.getByText("This address was refused at startup because it is invalid, so Yomi isn't using it. Enter a valid https address and save it."),
    ).toBeTruthy();
    expect(field.getAttribute("aria-invalid")).toBe("true");
    expect(screen.queryByText("You have unsaved changes")).toBeNull();
  });

  it("does not show a missing Yomi Connect registration as a problem while an own address is in effect", async () => {
    srv.settings = {
      ...baseSettings,
      addressMode: "custom",
      customUrl: "https://tv.example.com",
      customUrlEffective: "https://tv.example.com",
      customUrlSource: "setting",
    };
    srv.routes["GET /status"] = () => [
      200,
      { ...status, connect: { ...status.connect!, state: "error", registered: false, hostname: "", lastError: "register_failed", lastErrorDetail: "HTTP 502" } },
    ];
    start();
    await loaded();
    expect(await screen.findByText("Not used (own address)")).toBeTruthy();
    expect(screen.queryByText("Not registered")).toBeNull();
    expect(screen.queryByText("Registering with Yomi Connect failed.")).toBeNull();
    expect(screen.getByText("https://tv.example.com", { selector: "code" })).toBeTruthy();
  });

  it("shows the own address and no certificate while Yomi Connect only handles pairing", async () => {
    srv.settings = {
      ...baseSettings,
      addressMode: "custom",
      customUrl: "https://tv.example.com",
      customUrlEffective: "https://tv.example.com",
      customUrlSource: "setting",
    };
    srv.routes["GET /status"] = () => [200, { ...status, connect: { ...status.connect!, certificateExpiresAt: null } }];
    start();
    await loaded();
    expect(await screen.findByText("https://tv.example.com", { selector: "code" })).toBeTruthy();
    expect(screen.getByText("Connected")).toBeTruthy();
    expect(screen.queryByText("abc.yomi.direct")).toBeNull();
    expect(screen.queryByText("Waiting for the certificate")).toBeNull();
  });
});

describe("Network save bar", () => {
  it("discards an unsaved address too", async () => {
    start();
    await loaded();
    fireEvent.click(screen.getByRole("radio", { name: /Own address/ }));
    fireEvent.input(screen.getByLabelText("HTTPS address"), { target: { value: "https://yomi.example.org" } });
    fireEvent.click(screen.getByRole("button", { name: "Discard" }));
    expect((screen.getByRole("radio", { name: /Automatic via Yomi Connect/ }) as HTMLInputElement).checked).toBe(true);
    expect(screen.queryByText("You have unsaved changes")).toBeNull();
  });
});

describe("Network save bar field errors", () => {
  it("focuses the first invalid field and says so in the bar", async () => {
    start();
    await loaded();
    fireEvent.click(screen.getByRole("radio", { name: /Own address/ }));
    const save = screen.getByRole("button", { name: "Save" });
    save.focus();
    fireEvent.click(save);
    expect(await screen.findByText("Enter the HTTPS address, or choose another option.")).toBeTruthy();
    expect(document.activeElement).toBe(screen.getByLabelText("HTTPS address"));
    const bar = screen.getByRole("region", { name: "You have unsaved changes" });
    expect(within(bar).getByText("Check the highlighted fields.")).toBeTruthy();
  });
});

describe("Network unsaved changes", () => {
  it("asks for an unsaved address too", async () => {
    start();
    await loaded();
    fireEvent.click(screen.getByRole("radio", { name: /Own address/ }));
    fireEvent.input(screen.getByLabelText("HTTPS address"), { target: { value: "https://yomi.example.org" } });
    fireEvent.click(screen.getByRole("link", { name: "Devices" }));
    expect(await screen.findByRole("dialog", { name: "Discard changes?" })).toBeTruthy();
  });
});

// On a VPS the admin screen only answers on the address in use, so after a
// change of address the page goes to the admin screen at the new one.
describe("Network on a VPS: going to the new address", () => {
  const vpsInternet = { vps: true, available: true, reason: "", enabled: true, adminEnabled: true, port: 8098 };

  afterEach(() => vi.restoreAllMocks());

  function at(host: string) {
    vi.spyOn(nav, "host").mockReturnValue(host);
    return vi.spyOn(nav, "assign").mockImplementation(() => {});
  }

  it("opens the admin screen at the own address after switching to it", async () => {
    const assign = at("abc.yomi.direct:8098");
    srv.routes["GET /internet"] = () => [200, vpsInternet];
    start();
    await loaded();
    await waitFor(() => expect(screen.queryByRole("radio", { name: /Not set up/ })).toBeNull());
    fireEvent.click(screen.getByRole("radio", { name: /Own address/ }));
    fireEvent.input(screen.getByLabelText("HTTPS address"), { target: { value: "https://media.example.com" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    const dialog = await screen.findByRole("dialog", { name: "Use this address?" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Use this address" }));
    await waitFor(() => expect(assign).toHaveBeenCalledWith("https://media.example.com/admin/settings/network"));
  });

  it("opens the admin screen at the Yomi Connect address after switching back", async () => {
    const assign = at("media.example.com");
    srv.settings = { ...baseSettings, addressMode: "custom", customUrl: "https://media.example.com", customUrlEffective: "https://media.example.com", customUrlSource: "setting" };
    srv.routes["GET /internet"] = () => [200, vpsInternet];
    start();
    await loaded();
    await waitFor(() => expect(screen.queryByRole("radio", { name: /Not set up/ })).toBeNull());
    fireEvent.click(screen.getByRole("radio", { name: /Automatic via Yomi Connect/ }));
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(assign).toHaveBeenCalledWith("https://abc.yomi.direct:8098/admin/settings/network"));
  });

  it("stays through an SSH tunnel, where the admin screen keeps working", async () => {
    const assign = at("127.0.0.1:8098");
    srv.routes["GET /internet"] = () => [200, vpsInternet];
    start();
    await loaded();
    await waitFor(() => expect(screen.queryByRole("radio", { name: /Not set up/ })).toBeNull());
    fireEvent.click(screen.getByRole("radio", { name: /Own address/ }));
    fireEvent.input(screen.getByLabelText("HTTPS address"), { target: { value: "https://media.example.com" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    fireEvent.click(within(await screen.findByRole("dialog", { name: "Use this address?" })).getByRole("button", { name: "Use this address" }));
    expect(await screen.findByText("Settings saved.")).toBeTruthy();
    expect(assign).not.toHaveBeenCalled();
  });
});
