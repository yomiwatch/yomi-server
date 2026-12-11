import { fireEvent, screen, waitFor } from "@solidjs/testing-library";
import { beforeEach, describe, expect, it } from "vitest";
import type { SegmentSource, SegmentStatus } from "../../api/types";
import { open, srv, useFakeServer } from "./testServer";

useFakeServer();

let sources: SegmentSource[];
let status: SegmentStatus;

beforeEach(() => {
  sources = [
    { id: "chapters", name: "Chapters in the file", enabled: true },
    { id: "theintrodb", name: "TheIntroDB", enabled: true },
  ];
  status = { enabled: true, files: 1800, withSegments: 1234, queued: 12, running: false, stoppedUntil: 0 };
  srv.routes["GET /segments/sources"] = () => [200, sources];
  srv.routes["PUT /segments/sources"] = (b) => {
    const body = b as { order?: string[]; enabled?: Record<string, boolean> };
    let list = sources.map((s) => ({ ...s, enabled: body.enabled?.[s.id] ?? s.enabled }));
    if (body.order) list = body.order.map((id) => list.find((s) => s.id === id)!);
    sources = list;
    return [200, list];
  };
  srv.routes["GET /segments/status"] = () => [200, status];
});

const names = () => [...document.querySelectorAll(".provider-name")].map((el) => el.textContent);

describe("Segments", () => {
  it("lists the sources in order with switches and the credit", async () => {
    open("settings/segments");
    await screen.findByText("TheIntroDB");
    expect(screen.getByRole("heading", { level: 1, name: "Segments" })).toBeTruthy();
    expect(names()).toEqual(["Chapters in the file", "TheIntroDB"]);
    expect(screen.getAllByRole("switch").length).toBe(2);
    const link = screen.getByRole("link", { name: "TheIntroDB (theintrodb.org)" }) as HTMLAnchorElement;
    expect(link.href).toBe("https://theintrodb.org/");
    expect(screen.getByText(/Segment timestamps from/)).toBeTruthy();
  });

  it("saves the order and the switches", async () => {
    open("settings/segments");
    await screen.findByText("TheIntroDB");
    fireEvent.click(screen.getByRole("button", { name: "Move TheIntroDB up" }));
    fireEvent.click(screen.getAllByRole("switch")[1]);
    fireEvent.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(srv.calls).toContain("PUT /segments/sources"));
    expect(srv.bodies["PUT /segments/sources"]).toEqual({ order: ["theintrodb", "chapters"], enabled: { chapters: false } });
    await screen.findByText("Settings saved.");
  });

  it("shows the counts and the files waiting", async () => {
    open("settings/segments");
    await screen.findByText(/1,234 of 1,800 episodes and movies have segments · 12 waiting/);
    expect(screen.queryByText(/daily limit/)).toBeNull();
  });

  it("says when lookups go on after the daily limit", async () => {
    status = { ...status, queued: 0, stoppedUntil: 1700000000 };
    open("settings/segments");
    await screen.findByText(/TheIntroDB reached its daily limit; lookups go on at/);
    expect(screen.queryByText(/waiting/)).toBeNull();
  });

  it("leaves the status away when the server has no segment worker", async () => {
    srv.routes["GET /segments/status"] = () => [409, { error: "off", code: "segments_off" }];
    open("settings/segments");
    await screen.findByText("TheIntroDB");
    expect(screen.queryByText(/have segments/)).toBeNull();
  });
});
