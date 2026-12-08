import { fireEvent, screen, waitFor, within } from "@solidjs/testing-library";
import { describe, expect, it } from "vitest";
import type { HardwareResult } from "../../api/types";
import { setLang } from "../../i18n";
import { baseSettings, open, srv, useFakeServer, type Reply } from "./testServer";

useFakeServer();

function start() {
  open("settings/transcoding");
}

async function loaded(): Promise<HTMLInputElement> {
  return (await screen.findByLabelText("Transcodes at the same time (max.)")) as HTMLInputElement;
}

describe("Transcoding", () => {
  it("loads the settings", async () => {
    start();
    expect((await loaded()).value).toBe("2");
    expect(screen.getByRole("heading", { level: 1, name: "Transcoding" })).toBeTruthy();
    // The page's heading names the card: no second "Transcoding" above it.
    expect(screen.queryByRole("heading", { level: 2, name: "Transcoding" })).toBeNull();
    expect(screen.getByRole("region", { name: "Transcoding" })).toBeTruthy();
    expect((screen.getByLabelText("Temporary folder") as HTMLInputElement).value).toBe("/transcode");
    expect((screen.getByLabelText("Temporary folder") as HTMLInputElement).readOnly).toBe(true);
    // Nothing changed: no save bar.
    expect(screen.queryByRole("button", { name: "Save" })).toBeNull();
    expect(screen.queryByText("You have unsaved changes")).toBeNull();
  });

  it("refuses a limit outside 1 to 8 at the field, without sending it", async () => {
    start();
    const max = await loaded();
    fireEvent.input(max, { target: { value: "9" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Choose a number from 1 to 8.")).toBeTruthy();
    expect(max.getAttribute("aria-invalid")).toBe("true");
    expect(document.activeElement).toBe(max);
    expect(screen.getByText("Check the highlighted fields.")).toBeTruthy();
    expect(srv.calls).not.toContain("PUT /settings");
  });

  it("does not nest field wrappers", async () => {
    start();
    await loaded();
    expect(document.querySelector(".field .field")).toBeNull();
  });

  it("sends only maxTranscodes when only that changed", async () => {
    start();
    await loaded();
    fireEvent.input(screen.getByLabelText("Transcodes at the same time (max.)"), { target: { value: "3" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(srv.bodies["PUT /settings"]).toEqual({ maxTranscodes: 3 }));
    expect(await screen.findByText("Settings saved.")).toBeTruthy();
  });

  it("shows an unset upload speed as empty", async () => {
    start();
    await loaded();
    expect((screen.getByLabelText("Upload speed at home (Mbit/s)") as HTMLInputElement).value).toBe("");
    expect(screen.getByText(/Not filled in: friends outside your home/)).toBeTruthy();
  });

  it("shows a set upload speed", async () => {
    srv.settings = { ...baseSettings, uploadMbps: 25 };
    start();
    await loaded();
    expect((screen.getByLabelText("Upload speed at home (Mbit/s)") as HTMLInputElement).value).toBe("25");
    expect(screen.queryByText(/Not filled in: friends outside your home/)).toBeNull();
  });

  it("saves the upload speed with the form", async () => {
    start();
    await loaded();
    fireEvent.input(screen.getByLabelText("Upload speed at home (Mbit/s)"), { target: { value: "25" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(srv.bodies["PUT /settings"]).toEqual({ uploadMbps: 25 }));
  });

  it("clears the upload speed", async () => {
    srv.settings = { ...baseSettings, uploadMbps: 25 };
    start();
    await loaded();
    fireEvent.input(screen.getByLabelText("Upload speed at home (Mbit/s)"), { target: { value: "" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(srv.bodies["PUT /settings"]).toEqual({ uploadMbps: null }));
  });

  it("shows a server error on the upload field", async () => {
    srv.routes["PUT /settings"] = () => [400, { error: "bad", code: "invalid_upload_speed" }];
    start();
    await loaded();
    fireEvent.input(screen.getByLabelText("Upload speed at home (Mbit/s)"), { target: { value: "20000" } });
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText("Fill in a whole number of Mbit/s, from 1 to 10000.")).toBeTruthy();
  });

  it("shows the Docker setting and sends null for Use Docker setting", async () => {
    srv.settings = { ...baseSettings, maxTranscodes: 4, maxTranscodesSource: "setting" };
    start();
    await loaded();
    fireEvent.click(screen.getByRole("button", { name: "Use Docker setting" }));
    // The Docker hint comes first; the remote hint stays after it.
    expect(
      screen.getByText("After saving, the Docker setting applies (or the default of 2). Viewers outside your home use at most one fewer, so one stays free for home (with 1 they may use it)."),
    ).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(srv.bodies["PUT /settings"]).toEqual({ maxTranscodes: null }));
  });

  it("says when the limit comes from the Docker setting", async () => {
    srv.settings = { ...baseSettings, maxTranscodes: 3, maxTranscodesSource: "env" };
    start();
    await loaded();
    expect(screen.getByText("From the Docker setting. Viewers outside your home use at most one fewer, so one stays free for home (with 1 they may use it).")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Use Docker setting" })).toBeNull();
  });

  it("shows busy during the hardware test and then the new kind", async () => {
    let finish!: (r: Reply) => void;
    srv.routes["POST /hardware/test"] = () => new Promise<Reply>((resolve) => (finish = resolve));
    start();
    await loaded();
    await screen.findByRole("option", { name: "Automatic (found: CPU)" });
    const button = screen.getByRole("button", { name: "Test hardware again" });
    fireEvent.click(button);
    await waitFor(() => expect(button.getAttribute("aria-busy")).toBe("true"));
    expect(screen.getByText("Testing… this can take up to 2 minutes.")).toBeTruthy();
    const result: HardwareResult = { kind: "qsv", device: "/dev/dri/renderD128", h264: true, hevc: true, tonemap: true, speed4K: 3 };
    finish([200, result]);
    expect(await screen.findByRole("option", { name: "Automatic (found: Intel Quick Sync)" })).toBeTruthy();
    expect(button.getAttribute("aria-busy")).toBeNull();
    expect(srv.calls).toContain("POST /hardware/test");
  });

  it("stops the hardware test when leaving the page", async () => {
    let finish!: (r: Reply) => void;
    srv.routes["POST /hardware/test"] = () => new Promise<Reply>((resolve) => (finish = resolve));
    start();
    await loaded();
    fireEvent.click(screen.getByRole("button", { name: "Test hardware again" }));
    await waitFor(() => expect(srv.calls).toContain("POST /hardware/test"));
    expect(srv.signals["POST /hardware/test"]?.aborted).toBe(false);
    const statusPolls = () => srv.calls.filter((c) => c === "GET /status").length;
    fireEvent.click(screen.getByRole("link", { name: "Devices" }));
    await screen.findByRole("heading", { level: 1, name: "Devices" });
    expect(srv.signals["POST /hardware/test"]?.aborted).toBe(true);
    const before = statusPolls();
    finish([200, { kind: "qsv", device: "", h264: true, hevc: true, tonemap: true, speed4K: 3 }]);
    await new Promise((r) => setTimeout(r, 20));
    // No refresh of the status that a finished test would ask for.
    expect(statusPolls()).toBe(before);
  });

  it("translates a hardware test timeout", async () => {
    srv.routes["POST /hardware/test"] = () => [504, { error: "hardware test timed out", code: "hardware_test_timeout" }];
    start();
    await loaded();
    fireEvent.click(screen.getByRole("button", { name: "Test hardware again" }));
    expect(await screen.findByText("The hardware test took too long. The previous result stays in use.")).toBeTruthy();
  });
});

describe("Transcoding video conversion", () => {
  const convert = () => screen.getByLabelText("Convert video") as HTMLSelectElement;
  const choose = (value: string) => fireEvent.change(convert(), { target: { value } });

  it("is a choice in the conversion select, on (automatic) by default, also when the server doesn't say", async () => {
    srv.settings = { ...baseSettings };
    delete srv.settings.transcodeVideo;
    start();
    await loaded();
    expect(screen.queryByRole("switch", { name: "Convert video" })).toBeNull();
    expect([...convert().options].map((o) => o.value)).toEqual(["auto", "cpu", "off"]);
    expect(convert().value).toBe("auto");
    expect(screen.queryByText("You have unsaved changes")).toBeNull();
  });

  it("choosing Off disables the limit field and saves only transcodeVideo", async () => {
    srv.settings = { ...baseSettings, transcodeVideo: true };
    start();
    await loaded();
    choose("off");
    expect(convert().value).toBe("off");
    expect(screen.getByText(/are only copied/i)).toBeTruthy();
    expect((screen.getByLabelText("Transcodes at the same time (max.)") as HTMLInputElement).disabled).toBe(true);
    const bar = await screen.findByRole("region", { name: "You have unsaved changes" });
    fireEvent.click(within(bar).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(srv.bodies["PUT /settings"]).toEqual({ transcodeVideo: false }));
    expect(await screen.findByText("Settings saved.")).toBeTruthy();
    expect(convert().value).toBe("off");
  });

  it("shows Off as saved; choosing CPU only turns conversion back on with that mode", async () => {
    srv.settings = { ...baseSettings, transcodeVideo: false };
    start();
    await loaded();
    expect(convert().value).toBe("off");
    expect((screen.getByLabelText("Transcodes at the same time (max.)") as HTMLInputElement).disabled).toBe(true);
    choose("cpu");
    expect((screen.getByLabelText("Transcodes at the same time (max.)") as HTMLInputElement).disabled).toBe(false);
    const bar = await screen.findByRole("region", { name: "You have unsaved changes" });
    fireEvent.click(within(bar).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(srv.bodies["PUT /settings"]).toEqual({ transcodeVideo: true, hardwareMode: "cpu" }));
  });

  it("Discard turns Off back", async () => {
    srv.settings = { ...baseSettings, transcodeVideo: false };
    start();
    await loaded();
    choose("auto");
    fireEvent.click(screen.getByRole("button", { name: "Discard" }));
    expect(convert().value).toBe("off");
  });

  it("speaks Dutch", async () => {
    setLang("nl");
    start();
    await screen.findByLabelText("Omzetten");
    const select = screen.getByLabelText("Omzetten") as HTMLSelectElement;
    expect([...select.options].map((o) => o.textContent)).toContain("Uit");
  });
});
