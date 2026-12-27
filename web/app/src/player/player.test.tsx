import { Route, Router } from "@solidjs/router";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@solidjs/testing-library";
import userEvent from "@testing-library/user-event";
import { createSignal } from "solid-js";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { TvApi } from "@yomiwatch/sdk/api/tv";
import type { Decision, Detail, Segment } from "@yomiwatch/sdk/api/types";
import type { Playback, PlaybackApi, PlaybackState } from "@yomiwatch/sdk/player/session";
import { errorText } from "../i18n";
import { SessionContext, type WebSession } from "../state/session";
import { HIDE_CONTROLS_MS, PlayerPage, isTopCue } from "./PlayerPage";

afterEach(() => {
  cleanup();
  localStorage.clear();
  vi.unstubAllGlobals();
});

interface FakePlayback extends Playback {
  itemId: number;
  setState(s: PlaybackState): void;
  setPosition(s: number): void;
  start: ReturnType<typeof vi.fn<Playback["start"]>>;
  togglePause: ReturnType<typeof vi.fn<Playback["togglePause"]>>;
  changeTracks: ReturnType<typeof vi.fn<Playback["changeTracks"]>>;
  stop: ReturnType<typeof vi.fn<Playback["stop"]>>;
  seekTo: ReturnType<typeof vi.fn<Playback["seekTo"]>>;
}

/** startSkip: the certain recap start() opens after, as the real session does when the start falls in it. */
function fakePlayback(durationS: number, dec: Decision | null = null, startSkip: Segment | null = null): FakePlayback {
  const [state, setState] = createSignal<PlaybackState>({ kind: "loading" });
  const [decision] = createSignal<Decision | null>(dec);
  let pos = 0;
  let skipped: Segment | null = null;
  const fake: FakePlayback = {
    itemId: 0,
    state,
    decision,
    setState,
    setPosition: (s) => (pos = s),
    position: () => pos,
    duration: () => durationS,
    startSkip: () => skipped,
    start: vi.fn(async (id: number, at: number, _opts?: { skipRecap?: boolean }) => {
      fake.itemId = id;
      skipped = startSkip;
      pos = startSkip ? (startSkip.endS ?? durationS) : at;
      setState({ kind: "playing" });
    }),
    togglePause: vi.fn(() => {
      setState({ kind: state().kind === "playing" ? "paused" : "playing" });
    }),
    changeTracks: vi.fn(async () => {}),
    seekTo: vi.fn(async () => {}),
    stop: vi.fn(async () => {}),
  };
  return fake;
}

const episode = (id: number, over: Partial<Detail> = {}): Detail => ({
  id,
  kind: "episode",
  title: `Episode ${id}`,
  seriesTitle: "The Rings of Power",
  season: 2,
  episode: 3,
  seriesId: 100,
  addedAt: 0,
  images: { poster: "", backdrop: "", logo: "", still: "" },
  favorite: false,
  durationS: 3840,
  audio: [{ index: 1, codec: "eac3", language: "en", channels: 6, default: true }],
  subtitles: [
    { index: 2, codec: "subrip", language: "en", image: false, default: false, forced: false },
    { index: 3, codec: "subrip", language: "nl", image: false, default: false, forced: false },
  ],
  ...over,
});

function mount(
  path: string,
  details: Record<number, Detail>,
  opts: {
    canPlay?: boolean;
    decision?: Decision;
    trackChoice?: (id: number, c: { audioLanguage: string; subtitleLanguage: string }) => Promise<void>;
    clearTrackChoice?: (id: number) => Promise<void>;
    startSkip?: Segment;
  } = {},
) {
  vi.stubGlobal("scrollTo", () => {});
  window.history.pushState({}, "", "/web/title/100");
  window.history.pushState({}, "", "/web" + path);
  const playbacks: FakePlayback[] = [];
  const makePlayback = vi.fn((_video: HTMLVideoElement, _api: PlaybackApi, _profileId: number) => {
    const p = fakePlayback(3840, opts.decision ?? null, opts.startSkip ?? null);
    playbacks.push(p);
    return p;
  });
  const tv = {
    item: vi.fn(async (id: number) => {
      const d = details[id];
      if (!d) throw new Error(`no detail ${id}`);
      return d;
    }),
    trackChoice: vi.fn(opts.trackChoice ?? (async () => {})),
    clearTrackChoice: vi.fn(opts.clearTrackChoice ?? (async () => {})),
    absolute: (p: string) => p,
  } as unknown as TvApi;
  const session = {
    tv,
    profile: () => ({ id: 4, name: "Anna", color: "green", hasPin: false }),
    handleAuthError: vi.fn(() => false),
  } as unknown as WebSession;
  render(() => (
    <SessionContext.Provider value={session}>
      <Router base="/web">
        <Route
          path="/watch/:id"
          component={() => <PlayerPage makePlayback={makePlayback} canPlay={() => opts.canPlay ?? true} />}
        />
        <Route path="*" component={() => <main data-testid="elsewhere" />} />
      </Router>
    </SessionContext.Provider>
  ));
  return {
    playbacks,
    makePlayback,
    session,
    tv: tv as TvApi & { item: ReturnType<typeof vi.fn>; trackChoice: ReturnType<typeof vi.fn>; clearTrackChoice: ReturnType<typeof vi.fn> },
  };
}

describe("player", () => {
  it("starts at the t parameter", async () => {
    const { playbacks } = mount("/watch/5?t=600", { 5: episode(5) });
    await waitFor(() => expect(playbacks[0]?.start).toHaveBeenCalledWith(5, 600));
    expect(await screen.findByText("The Rings of Power")).toBeTruthy();
    // The code dimmed, the episode title as the lead: two parts, no dot between them.
    expect(screen.getByText("S2 · E3").classList.contains("meta-lead")).toBe(false);
    expect(screen.getByText("Episode 5").classList.contains("meta-lead")).toBe(true);
  });

  it("space toggles pause", async () => {
    const { playbacks } = mount("/watch/5?t=0", { 5: episode(5) });
    await waitFor(() => expect(playbacks[0]?.state().kind).toBe("playing"));
    fireEvent.keyDown(document.body, { key: " " });
    expect(playbacks[0].togglePause).toHaveBeenCalledTimes(1);
    expect(playbacks[0].state().kind).toBe("paused");
    fireEvent.keyDown(document.body, { key: "k" });
    expect(playbacks[0].togglePause).toHaveBeenCalledTimes(2);
  });

  it("arrows seek 10 seconds", async () => {
    const { playbacks } = mount("/watch/5?t=600", { 5: episode(5) });
    await waitFor(() => expect(playbacks[0]?.state().kind).toBe("playing"));
    fireEvent.keyDown(document.body, { key: "ArrowRight" });
    expect(playbacks[0].seekTo).toHaveBeenLastCalledWith(610);
    fireEvent.keyDown(document.body, { key: "ArrowLeft" });
    expect(playbacks[0].seekTo).toHaveBeenLastCalledWith(590);
  });

  it("choosing a subtitle restarts with it and remembers the languages on the server", async () => {
    const user = userEvent.setup();
    const decision = { audioIndex: 1, subtitleIndex: -1, subtitle: "" } as unknown as Decision;
    const { playbacks, tv } = mount("/watch/5?t=0", { 5: episode(5) }, { decision });
    await waitFor(() => expect(playbacks[0]?.state().kind).toBe("playing"));
    await screen.findByText("The Rings of Power");
    await user.click(screen.getByRole("button", { name: "Audio & subtitles" }));
    expect(screen.getByText("AUDIO")).toBeTruthy();
    expect(screen.getByText("SUBTITLES")).toBeTruthy();
    expect(screen.getByRole("radio", { name: "Off" })).toBeTruthy();
    await user.click(screen.getByRole("radio", { name: "Dutch" }));
    expect(playbacks[0].changeTracks).toHaveBeenCalledWith(1, 3);
    expect(tv.trackChoice).toHaveBeenCalledWith(5, { audioLanguage: "en", subtitleLanguage: "nl" });
    expect(localStorage.getItem("yomi.tracks.4")).toBeNull();
    expect(screen.queryByText("Couldn't remember this choice")).toBeNull();
  });

  it("stores the track's own language code, and Off as an empty subtitle language", async () => {
    const user = userEvent.setup();
    const decision = { audioIndex: 1, subtitleIndex: 2, subtitle: "vtt" } as unknown as Decision;
    const d = episode(5, {
      audio: [
        { index: 1, codec: "eac3", language: "eng", channels: 6, default: true },
        { index: 4, codec: "aac", language: "DUT", channels: 2, default: false },
      ],
    });
    const { playbacks, tv } = mount("/watch/5?t=0", { 5: d }, { decision });
    await waitFor(() => expect(playbacks[0]?.state().kind).toBe("playing"));
    await screen.findByText("The Rings of Power");
    await user.click(screen.getByRole("button", { name: "Audio & subtitles" }));
    await user.click(screen.getByRole("radio", { name: "Off" }));
    expect(playbacks[0].changeTracks).toHaveBeenLastCalledWith(1, null);
    expect(tv.trackChoice).toHaveBeenLastCalledWith(5, { audioLanguage: "eng", subtitleLanguage: "" });
  });

  it("a failed save shows a short notice and keeps playing", async () => {
    const user = userEvent.setup();
    const decision = { audioIndex: 1, subtitleIndex: -1, subtitle: "" } as unknown as Decision;
    const { playbacks, tv } = mount("/watch/5?t=0", { 5: episode(5) }, { decision, trackChoice: async () => Promise.reject(new Error("offline")) });
    await waitFor(() => expect(playbacks[0]?.state().kind).toBe("playing"));
    await screen.findByText("The Rings of Power");
    await user.click(screen.getByRole("button", { name: "Audio & subtitles" }));
    await user.click(screen.getByRole("radio", { name: "Dutch" }));
    expect(playbacks[0].changeTracks).toHaveBeenCalledWith(1, 3);
    expect(tv.trackChoice).toHaveBeenCalled();
    expect(await screen.findByText("Couldn't remember this choice")).toBeTruthy();
    expect(playbacks[0].state().kind).toBe("playing");
    expect(playbacks[0].stop).not.toHaveBeenCalled();
  });

  it("a save refused for the session goes to the session, without a notice", async () => {
    const user = userEvent.setup();
    const decision = { audioIndex: 1, subtitleIndex: -1, subtitle: "" } as unknown as Decision;
    const refused = new Error("session gone");
    const { playbacks, session } = mount("/watch/5?t=0", { 5: episode(5) }, { decision, trackChoice: async () => Promise.reject(refused) });
    (session.handleAuthError as ReturnType<typeof vi.fn>).mockImplementation((e: unknown) => e === refused);
    await waitFor(() => expect(playbacks[0]?.state().kind).toBe("playing"));
    await screen.findByText("The Rings of Power");
    await user.click(screen.getByRole("button", { name: "Audio & subtitles" }));
    await user.click(screen.getByRole("radio", { name: "Dutch" }));
    await waitFor(() => expect(session.handleAuthError).toHaveBeenCalledWith(refused));
    await new Promise((r) => setTimeout(r, 20));
    expect(screen.queryByText("Couldn't remember this choice")).toBeNull();
  });

  it("does not remember a subtitle without a known language", async () => {
    const user = userEvent.setup();
    const decision = { audioIndex: 1, subtitleIndex: -1, subtitle: "" } as unknown as Decision;
    const d = episode(5, { subtitles: [{ index: 7, codec: "subrip", image: false, default: false, forced: false }] });
    const { playbacks, tv } = mount("/watch/5?t=0", { 5: d }, { decision });
    await waitFor(() => expect(playbacks[0]?.state().kind).toBe("playing"));
    await screen.findByText("The Rings of Power");
    await user.click(screen.getByRole("button", { name: "Audio & subtitles" }));
    await user.click(screen.getByRole("radio", { name: "Unknown language" }));
    expect(playbacks[0].changeTracks).toHaveBeenCalledWith(1, 7);
    expect(tv.trackChoice).not.toHaveBeenCalled();
  });

  describe("segments", () => {
    async function play(over: Partial<Detail>, at = 0, startSkip?: Segment) {
      vi.useFakeTimers({ shouldAdvanceTime: true });
      const m = mount(`/watch/5?t=${at}`, { 5: episode(5, over), 7: episode(7) }, { startSkip });
      await waitFor(() => expect(m.playbacks[0]?.state().kind).toBe("playing"));
      await screen.findByText("Episode 5");
      return m;
    }
    afterEach(() => vi.useRealTimers());

    it("skips an intro with its button", async () => {
      const { playbacks } = await play({ segments: [{ kind: "intro", startS: 30, endS: 120, auto: false }] });
      expect(screen.queryByRole("button", { name: "Skip intro" })).toBeNull();
      playbacks[0].setPosition(40);
      await vi.advanceTimersByTimeAsync(600);
      fireEvent.click(await screen.findByRole("button", { name: "Skip intro" }));
      expect(playbacks[0].seekTo).toHaveBeenCalledWith(120);
    });

    it("keeps the skip button while the controls are idle", async () => {
      const { playbacks } = await play({ segments: [{ kind: "intro", startS: 30, endS: 120, auto: false }] });
      playbacks[0].setPosition(40);
      await vi.advanceTimersByTimeAsync(600);
      await screen.findByRole("button", { name: "Skip intro" });
      await vi.advanceTimersByTimeAsync(HIDE_CONTROLS_MS + 500);
      expect(document.querySelector(".pl-ui-hidden")).not.toBeNull();
      const btn = screen.getByRole("button", { name: "Skip intro" });
      expect(btn.closest(".pl-ui")).toBeNull();
    });

    it("skips a certain recap once, with a notice and no button", async () => {
      const { playbacks } = await play({ segments: [{ kind: "recap", startS: 0, endS: 60, auto: true }] });
      playbacks[0].setPosition(5);
      await vi.advanceTimersByTimeAsync(600);
      expect(playbacks[0].seekTo).toHaveBeenCalledWith(60);
      expect(await screen.findByText("Recap skipped")).toBeTruthy();
      playbacks[0].setPosition(5);
      await vi.advanceTimersByTimeAsync(600);
      expect(playbacks[0].seekTo).toHaveBeenCalledTimes(1);
      expect(screen.queryByRole("button", { name: "Skip recap" })).toBeNull();
    });

    it("skips a certain recap only once playback runs, not while loading", async () => {
      const { playbacks } = await play({ segments: [{ kind: "recap", startS: 0, endS: 60, auto: true }] });
      playbacks[0].setState({ kind: "loading" });
      playbacks[0].setPosition(0);
      await vi.advanceTimersByTimeAsync(600);
      expect(playbacks[0].seekTo).not.toHaveBeenCalled();
      expect(screen.queryByText("Recap skipped")).toBeNull();
      playbacks[0].setState({ kind: "playing" });
      await vi.advanceTimersByTimeAsync(600);
      expect(playbacks[0].seekTo).toHaveBeenCalledWith(60);
    });

    it("started right after a certain recap: a notice once, no seek", async () => {
      const recap: Segment = { kind: "recap", startS: 0, endS: 60, auto: true };
      const { playbacks } = await play({ segments: [recap] }, 0, recap);
      expect(await screen.findByText("Recap skipped")).toBeTruthy();
      await vi.advanceTimersByTimeAsync(5000);
      expect(screen.queryByText("Recap skipped")).toBeNull();
      playbacks[0].setState({ kind: "paused" });
      playbacks[0].setState({ kind: "playing" });
      await vi.advanceTimersByTimeAsync(600);
      expect(screen.queryByText("Recap skipped")).toBeNull(); // once, not on every play
      expect(playbacks[0].seekTo).not.toHaveBeenCalled();
    });

    it("started right after a certain recap: going back into it plays it", async () => {
      const recap: Segment = { kind: "recap", startS: 0, endS: 60, auto: true };
      const { playbacks } = await play({ segments: [recap] }, 0, recap);
      await vi.advanceTimersByTimeAsync(600);
      playbacks[0].setPosition(0);
      await vi.advanceTimersByTimeAsync(600);
      playbacks[0].setPosition(5);
      await vi.advanceTimersByTimeAsync(600);
      expect(playbacks[0].seekTo).not.toHaveBeenCalled();
    });

    it("a retry after going back into a recap keeps the position and does not skip it again", async () => {
      const user = userEvent.setup();
      const recap: Segment = { kind: "recap", startS: 0, endS: 60, auto: true };
      const { playbacks } = await play({ segments: [recap] }, 0, recap);
      expect(playbacks[0].start).toHaveBeenCalledWith(5, 0); // the first start: default skipping
      playbacks[0].setPosition(5);
      playbacks[0].setState({ kind: "failed", code: "cannot_play" });
      await user.click(await screen.findByRole("button", { name: "Try again" }));
      expect(playbacks[0].start).toHaveBeenLastCalledWith(5, 5, { skipRecap: false });
    });

    it("offers a button for an uncertain recap", async () => {
      const { playbacks } = await play({ segments: [{ kind: "recap", startS: 0, endS: 60, auto: false }] });
      playbacks[0].setPosition(5);
      await vi.advanceTimersByTimeAsync(600);
      expect(await screen.findByRole("button", { name: "Skip recap" })).toBeTruthy();
      expect(playbacks[0].seekTo).not.toHaveBeenCalled();
    });

    it("hides the skip button while a panel is open", async () => {
      const { playbacks } = await play({ segments: [{ kind: "intro", startS: 30, endS: 120, auto: false }] });
      playbacks[0].setPosition(40);
      await vi.advanceTimersByTimeAsync(600);
      await screen.findByRole("button", { name: "Skip intro" });
      fireEvent.click(screen.getByRole("button", { name: "Settings" }));
      expect(screen.queryByRole("button", { name: "Skip intro" })).toBeNull();
      fireEvent.click(screen.getByRole("button", { name: "Settings" }));
      expect(screen.getByRole("button", { name: "Skip intro" })).toBeTruthy();
    });
  });

  describe("next episode card", () => {
    const FAKE = ["setTimeout", "clearTimeout", "setInterval", "clearInterval", "Date", "performance"] as const;
    const next = episode(7, {
      title: "The Eye",
      season: 2,
      episode: 4,
      images: { poster: "", backdrop: "", logo: "", still: "/img/7/still" },
      progress: { positionS: 120, durationS: 3840, watched: false },
    });
    async function near(over: Partial<Detail> = {}, at = 3700) {
      vi.useFakeTimers({ shouldAdvanceTime: true, toFake: [...FAKE] });
      const m = mount(`/watch/5?t=${at}`, { 5: episode(5, { nextEpisode: next, ...over }), 7: episode(7) });
      await waitFor(() => expect(m.playbacks[0]?.state().kind).toBe("playing"));
      await screen.findByText("Episode 5");
      return m;
    }
    afterEach(() => vi.useRealTimers());
    const card = () => screen.queryByTestId("pl-nextcard");
    const fill = () => document.querySelector<HTMLElement>(".pl-nextcard-fill");
    const fillState = () => fill()?.style.getPropertyValue("--pl-fill-state");
    const at = async (p: FakePlayback, s: number) => {
      p.setPosition(s);
      await vi.advanceTimersByTimeAsync(600);
    };
    const onNext = () => window.location.pathname + window.location.search === "/web/watch/7?t=120";
    const announcer = () => screen.getByTestId("pl-next-announce");

    it("shows the card from the credits with still, S · E and title, without a Next button in the control bar", async () => {
      const { playbacks } = await near({ segments: [{ kind: "credits", startS: 3264, endS: null, auto: false }] }, 3000);
      await at(playbacks[0], 3200);
      expect(card()).toBeNull();
      await at(playbacks[0], 3270);
      const c = card() as HTMLElement;
      expect(c).toBeTruthy();
      expect(c.querySelector("img")?.getAttribute("src")).toBe("/img/7/still?w=960");
      expect(within(c).getByText("S2 · E4")).toBeTruthy();
      expect(within(c).getByText("The Eye")).toBeTruthy();
      expect(within(c).getByRole("button", { name: "Next episode" })).toBeTruthy();
      expect(document.querySelector(".pl-ui .pl-next")).toBeNull();
      // uncertain credits: no fill before 30 seconds from the end
      expect(fill()).toBeNull();
      await at(playbacks[0], 3815);
      expect(fillState()).toBe("running");
    });

    it("stays while the controls hide", async () => {
      const { playbacks } = await near();
      await at(playbacks[0], 3815);
      await vi.advanceTimersByTimeAsync(HIDE_CONTROLS_MS + 500);
      expect(document.querySelector(".pl-ui-hidden")).not.toBeNull();
      expect(card()?.closest(".pl-ui")).toBeNull();
    });

    it("fills up and then plays the next episode", async () => {
      const { playbacks } = await near();
      await at(playbacks[0], 3815);
      expect(fillState()).toBe("running");
      expect(fill()?.style.getPropertyValue("--pl-fill-duration")).toBe("10s");
      await vi.advanceTimersByTimeAsync(8500);
      expect(onNext()).toBe(false);
      await vi.advanceTimersByTimeAsync(1500);
      await waitFor(() => expect(onNext()).toBe(true));
      expect(playbacks[0].stop).toHaveBeenCalled();
      await waitFor(() => expect(playbacks[1]?.start).toHaveBeenCalledWith(7, 120));
    });

    it("a click on the button plays the next episode at once", async () => {
      const { playbacks } = await near();
      await at(playbacks[0], 3815);
      fireEvent.click(within(card() as HTMLElement).getByRole("button", { name: "Next episode" }));
      await waitFor(() => expect(onNext()).toBe(true));
    });

    it("freezes while paused, also at the very end, and resumes from there", async () => {
      const { playbacks } = await near();
      await at(playbacks[0], 3815);
      await vi.advanceTimersByTimeAsync(9000);
      playbacks[0].setState({ kind: "paused" });
      await vi.advanceTimersByTimeAsync(0);
      expect(fillState()).toBe("paused");
      expect(Number.parseFloat(fill()?.style.getPropertyValue("--pl-fill-delay") ?? "0")).toBeLessThan(-8);
      await vi.advanceTimersByTimeAsync(30_000);
      expect(onNext()).toBe(false);
      playbacks[0].setState({ kind: "playing" });
      await vi.advanceTimersByTimeAsync(0);
      expect(fillState()).toBe("running");
      expect(onNext()).toBe(false);
      await vi.advanceTimersByTimeAsync(1500);
      await waitFor(() => expect(onNext()).toBe(true));
    });

    it("freezes while a panel is open (the card hides) and resumes when it closes", async () => {
      const { playbacks } = await near();
      await at(playbacks[0], 3815);
      await vi.advanceTimersByTimeAsync(5000);
      fireEvent.click(screen.getByRole("button", { name: "Settings" }));
      expect(card()).toBeNull();
      await vi.advanceTimersByTimeAsync(30_000);
      expect(onNext()).toBe(false);
      fireEvent.click(screen.getByRole("button", { name: "Settings" }));
      expect(fillState()).toBe("running");
      await vi.advanceTimersByTimeAsync(4000);
      expect(onNext()).toBe(false);
      await vi.advanceTimersByTimeAsync(1500);
      await waitFor(() => expect(onNext()).toBe(true));
    });

    it("seeking back out of the credits resets it; forward again starts from empty", async () => {
      const { playbacks } = await near();
      await at(playbacks[0], 3815);
      await vi.advanceTimersByTimeAsync(8000);
      await at(playbacks[0], 3000);
      expect(card()).toBeNull();
      await at(playbacks[0], 3815);
      expect(fill()?.style.getPropertyValue("--pl-fill-delay")).toBe("0s");
      await vi.advanceTimersByTimeAsync(8000);
      expect(onNext()).toBe(false);
      await vi.advanceTimersByTimeAsync(2500);
      await waitFor(() => expect(onNext()).toBe(true));
    });

    it("autoplay switched off removes the fill and nothing starts; on again starts from empty", async () => {
      const { playbacks } = await near();
      await at(playbacks[0], 3815);
      await vi.advanceTimersByTimeAsync(5000);
      fireEvent.click(screen.getByRole("button", { name: "Settings" }));
      fireEvent.click(screen.getByRole("switch", { name: "Autoplay" }));
      fireEvent.click(screen.getByRole("button", { name: "Settings" }));
      expect(card()).toBeTruthy();
      expect(fill()).toBeNull();
      await vi.advanceTimersByTimeAsync(30_000);
      expect(onNext()).toBe(false);
      fireEvent.click(screen.getByRole("button", { name: "Settings" }));
      fireEvent.click(screen.getByRole("switch", { name: "Autoplay" }));
      fireEvent.click(screen.getByRole("button", { name: "Settings" }));
      expect(fill()?.style.getPropertyValue("--pl-fill-delay")).toBe("0s");
      await vi.advanceTimersByTimeAsync(8000);
      expect(onNext()).toBe(false);
      await vi.advanceTimersByTimeAsync(2500);
      await waitFor(() => expect(onNext()).toBe(true));
    });

    it("at the end with autoplay on: the fill finishes, then the next episode", async () => {
      const { playbacks } = await near({}, 3800);
      playbacks[0].setState({ kind: "ended" });
      await vi.advanceTimersByTimeAsync(0);
      expect(onNext()).toBe(false);
      expect(card()).toBeTruthy();
      expect(fillState()).toBe("running");
      await vi.advanceTimersByTimeAsync(10_500);
      await waitFor(() => expect(onNext()).toBe(true));
    });

    it("at the end with autoplay off: stays on the card, nothing starts until the click", async () => {
      localStorage.setItem("yomi.autoplay", "off");
      const { playbacks } = await near({}, 3800);
      playbacks[0].setState({ kind: "ended" });
      await vi.advanceTimersByTimeAsync(60_000);
      expect(onNext()).toBe(false);
      expect(screen.queryByTestId("elsewhere")).toBeNull();
      expect(fill()).toBeNull();
      fireEvent.click(within(card() as HTMLElement).getByRole("button", { name: "Next episode" }));
      await waitFor(() => expect(onNext()).toBe(true));
    });

    it("at the end with a panel open: nothing starts until it closes", async () => {
      const { playbacks } = await near({}, 3800);
      fireEvent.click(screen.getByRole("button", { name: "Settings" }));
      playbacks[0].setState({ kind: "ended" });
      await vi.advanceTimersByTimeAsync(60_000);
      expect(onNext()).toBe(false);
      fireEvent.click(screen.getByRole("button", { name: "Settings" }));
      await vi.advanceTimersByTimeAsync(10_500);
      await waitFor(() => expect(onNext()).toBe(true));
    });

    it("without a next episode the end leaves the player, as before", async () => {
      vi.useFakeTimers({ shouldAdvanceTime: true, toFake: [...FAKE] });
      const { playbacks } = mount("/watch/5?t=3800", { 5: episode(5) });
      await waitFor(() => expect(playbacks[0]?.state().kind).toBe("playing"));
      await screen.findByText("Episode 5");
      await at(playbacks[0], 3815);
      expect(card()).toBeNull();
      playbacks[0].setState({ kind: "ended" });
      expect(await screen.findByTestId("elsewhere")).toBeTruthy();
      expect(playbacks[0].stop).toHaveBeenCalled();
    });

    it("announces the start of the fill once to screen readers", async () => {
      const { playbacks } = await near();
      expect(announcer().textContent).toBe("");
      expect(announcer().getAttribute("role")).toBe("status");
      await at(playbacks[0], 3815);
      expect(announcer().textContent).toBe("Next episode starts in 10 seconds");
      const node = announcer().firstChild;
      playbacks[0].setState({ kind: "paused" });
      await vi.advanceTimersByTimeAsync(0);
      playbacks[0].setState({ kind: "playing" });
      await vi.advanceTimersByTimeAsync(0);
      expect(announcer().textContent).toBe("Next episode starts in 10 seconds");
      expect(announcer().firstChild).toBe(node);
    });
  });

  describe("panels", () => {
    const decision: Decision = {
      method: "audio",
      videoCodec: "copy",
      audioCodec: "aac",
      audioIndex: 1,
      audioChannels: 2,
      subtitle: "vtt",
      subtitleIndex: 3,
      warnings: [],
      quality: null,
    };
    const video = () => document.querySelector("video") as HTMLVideoElement;
    async function open(over: Partial<Detail> = {}, dec: Decision = decision) {
      const user = userEvent.setup();
      const m = mount("/watch/5?t=0", { 5: episode(5, over) }, { decision: dec });
      await waitFor(() => expect(m.playbacks[0]?.state().kind).toBe("playing"));
      await screen.findByText("The Rings of Power");
      return { ...m, user };
    }
    const settings = async (user: ReturnType<typeof userEvent.setup>) => {
      await user.click(screen.getByRole("button", { name: "Settings" }));
      return screen.getByRole("region", { name: "Settings" });
    };

    it("Audio & subtitles: a check on the chosen tracks, the language and a detail line, Off first", async () => {
      const { user } = await open({
        subtitles: [
          { index: 2, codec: "subrip", language: "en", title: "SDH", image: false, default: false, forced: false },
          { index: 3, codec: "subrip", language: "nl", image: false, default: false, forced: false },
          { index: 4, codec: "pgs", language: "de", image: true, default: false, forced: false },
        ],
      });
      await user.click(screen.getByRole("button", { name: "Audio & subtitles" }));
      const panel = screen.getByRole("region", { name: "Audio & subtitles" });
      const english = within(within(panel).getByRole("radiogroup", { name: "AUDIO" })).getByRole("radio", { name: "English" });
      expect(english.getAttribute("aria-checked")).toBe("true");
      // Channels and codec as two parts, no dot between them (a hidden comma for screen readers).
      expect(english.textContent).toContain("5.1, Dolby Digital Plus");
      expect(english.textContent).not.toContain("·");
      const subs = within(within(panel).getByRole("radiogroup", { name: "SUBTITLES" })).getAllByRole("radio");
      expect(subs.map((r) => r.textContent)).toEqual(["Off", "EnglishSDH", "Dutch", "GermanImage subtitles. The video will be transcoded."]);
      expect(subs.map((r) => r.getAttribute("aria-checked"))).toEqual(["false", "false", "true", "false"]);
      expect(panel.querySelectorAll("[data-chosen]")).toHaveLength(2);
      expect(within(panel).queryByRole("button", { name: "Use profile default" })).toBeNull();
    });

    it("Audio & subtitles: a forced subtitle track has a Forced badge as its detail", async () => {
      const { user } = await open({
        subtitles: [{ index: 2, codec: "subrip", language: "nl", image: false, default: false, forced: true }],
      });
      await user.click(screen.getByRole("button", { name: "Audio & subtitles" }));
      const panel = screen.getByRole("region", { name: "Audio & subtitles" });
      const subs = within(panel).getByRole("radiogroup", { name: "SUBTITLES" });
      expect(within(subs).getByText("Forced").classList.contains("badge")).toBe(true);
    });

    it("Use profile default shows only for a title's own choice and goes back to the profile's tracks", async () => {
      const mine = { audioIndex: 1, subtitleIndex: 3, source: "title" as const };
      const { user, tv, playbacks } = await open({ tracks: mine });
      tv.item.mockImplementation(async () => episode(5, { tracks: { audioIndex: 1, subtitleIndex: 2, source: "profile" } }));
      await user.click(screen.getByRole("button", { name: "Audio & subtitles" }));
      await user.click(screen.getByRole("button", { name: "Use profile default" }));
      expect(tv.clearTrackChoice).toHaveBeenCalledWith(5);
      await waitFor(() => expect(playbacks[0].changeTracks).toHaveBeenCalledWith(1, 2));
      expect(screen.queryByRole("button", { name: "Use profile default" })).toBeNull();
      expect(screen.getByRole("region", { name: "Audio & subtitles" }).contains(document.activeElement)).toBe(true);
    });

    it("Use profile default appears after a choice of the viewer's own", async () => {
      const { user } = await open({ tracks: { audioIndex: 1, subtitleIndex: 3, source: "profile" } });
      await user.click(screen.getByRole("button", { name: "Audio & subtitles" }));
      expect(screen.queryByRole("button", { name: "Use profile default" })).toBeNull();
      await user.click(screen.getByRole("radio", { name: "Off" }));
      expect(screen.getByRole("button", { name: "Use profile default" })).toBeTruthy();
    });

    it("one panel at a time; the button and Escape close it, focus goes back to the button", async () => {
      const { user } = await open();
      const audioBtn = screen.getByRole("button", { name: "Audio & subtitles" });
      const settingsBtn = screen.getByRole("button", { name: "Settings" });
      await user.click(audioBtn);
      expect(audioBtn.getAttribute("aria-expanded")).toBe("true");
      expect(screen.getByRole("region", { name: "Audio & subtitles" }).contains(document.activeElement)).toBe(true);
      await user.click(settingsBtn);
      expect(screen.queryByRole("region", { name: "Audio & subtitles" })).toBeNull();
      expect(screen.getByRole("region", { name: "Settings" })).toBeTruthy();
      // the first row, not the Autoplay switch (on by default): Enter must not switch it off by accident
      expect(document.activeElement).toBe(screen.getByRole("button", { name: "Subtitle size: Normal" }));
      expect(audioBtn.getAttribute("aria-expanded")).toBe("false");
      expect(settingsBtn.getAttribute("aria-expanded")).toBe("true");
      await user.keyboard("{Escape}");
      expect(screen.queryByRole("region", { name: "Settings" })).toBeNull();
      expect(document.activeElement).toBe(settingsBtn);
      expect(screen.queryByTestId("elsewhere")).toBeNull(); // Escape closed the panel, not the player
      await user.click(audioBtn);
      await user.click(audioBtn);
      expect(screen.queryByRole("region", { name: "Audio & subtitles" })).toBeNull();
      expect(document.activeElement).toBe(audioBtn);
    });

    it("arrows do not seek while the focus is in an open panel", async () => {
      const { user, playbacks } = await open();
      await user.click(screen.getByRole("button", { name: "Audio & subtitles" }));
      expect(screen.getByRole("region", { name: "Audio & subtitles" }).contains(document.activeElement)).toBe(true);
      await user.keyboard("{ArrowRight}{ArrowLeft}");
      await settings(user);
      await user.keyboard("{ArrowRight}{ArrowLeft}");
      expect(playbacks[0].seekTo).not.toHaveBeenCalled();
      await user.keyboard("{Escape}");
      await user.keyboard("{ArrowRight}");
      expect(playbacks[0].seekTo).toHaveBeenCalledTimes(1);
    });

    it("Settings: Quality is read-only, Original or the lowered height", async () => {
      const { user } = await open();
      const panel = await settings(user);
      const quality = within(panel).getByText("Quality");
      expect(quality.nextElementSibling?.textContent).toBe("Original");
      expect(quality.closest("button")).toBeNull();
      cleanup();
      const again = await open({}, { ...decision, quality: { height: 480, kbps: 2000 } });
      const p2 = await settings(again.user);
      expect(within(p2).getByText("480p, matched to the connection").closest("button")).toBeNull();
    });

    it("Subtitle size cycles Small, Normal, Large, is stored and sizes the subtitles", async () => {
      const { user } = await open();
      const panel = await settings(user);
      await user.click(within(panel).getByRole("button", { name: "Subtitle size: Normal" }));
      expect(localStorage.getItem("yomi.subtitleSize")).toBe("large");
      expect(video().classList.contains("pl-video--sub-large")).toBe(true);
      await user.click(within(panel).getByRole("button", { name: "Subtitle size: Large" }));
      expect(video().classList.contains("pl-video--sub-small")).toBe(true);
      expect(video().classList.contains("pl-video--sub-large")).toBe(false);
      await user.click(within(panel).getByRole("button", { name: "Subtitle size: Small" }));
      expect(within(panel).getByRole("button", { name: "Subtitle size: Normal" })).toBeTruthy();
      expect(localStorage.getItem("yomi.subtitleSize")).toBe("normal");
      expect(video().className).toBe("pl-video");
    });

    it("Subtitle background switches between None and Box and is stored", async () => {
      const { user } = await open();
      const panel = await settings(user);
      const row = within(panel).getByRole("button", { name: "Subtitle background: None" });
      expect(video().classList.contains("pl-video--sub-box")).toBe(false);
      await user.click(row);
      expect(localStorage.getItem("yomi.subtitleBackground")).toBe("box");
      expect(video().classList.contains("pl-video--sub-box")).toBe(true);
      await user.click(within(panel).getByRole("button", { name: "Subtitle background: Box" }));
      expect(localStorage.getItem("yomi.subtitleBackground")).toBe("none");
      expect(video().classList.contains("pl-video--sub-box")).toBe(false);
    });

    it("reads stored settings, and an unknown stored value as the default", async () => {
      localStorage.setItem("yomi.subtitleSize", "small");
      localStorage.setItem("yomi.subtitleBackground", "box");
      localStorage.setItem("yomi.autoplay", "off");
      const first = await open();
      expect(video().classList.contains("pl-video--sub-small")).toBe(true);
      expect(video().classList.contains("pl-video--sub-box")).toBe(true);
      const p1 = await settings(first.user);
      expect(within(p1).getByRole("button", { name: "Subtitle size: Small" })).toBeTruthy();
      expect(within(p1).getByRole("button", { name: "Subtitle background: Box" })).toBeTruthy();
      expect(within(p1).getByRole("switch", { name: "Autoplay" }).getAttribute("aria-checked")).toBe("false");
      cleanup();
      localStorage.setItem("yomi.subtitleSize", "huge");
      localStorage.setItem("yomi.subtitleBackground", "outline");
      localStorage.setItem("yomi.autoplay", "maybe");
      const second = await open();
      expect(video().className).toBe("pl-video");
      const p2 = await settings(second.user);
      expect(within(p2).getByRole("button", { name: "Subtitle size: Normal" })).toBeTruthy();
      expect(within(p2).getByRole("button", { name: "Subtitle background: None" })).toBeTruthy();
      expect(within(p2).getByRole("switch", { name: "Autoplay" }).getAttribute("aria-checked")).toBe("true");
    });

    it("Playback speed cycles 0.75×, 1×, 1.25×, 1.5× from 1×, not stored", async () => {
      const { user } = await open();
      const panel = await settings(user);
      await user.click(within(panel).getByRole("button", { name: "Playback speed: 1×" }));
      expect(video().playbackRate).toBe(1.25);
      await user.click(within(panel).getByRole("button", { name: "Playback speed: 1.25×" }));
      await user.click(within(panel).getByRole("button", { name: "Playback speed: 1.5×" }));
      expect(video().playbackRate).toBe(0.75);
      expect(video().defaultPlaybackRate).toBe(0.75);
      expect(within(panel).getByRole("button", { name: "Playback speed: 0.75×" })).toBeTruthy();
      expect(Object.keys(localStorage).filter((k) => k.includes("speed"))).toEqual([]);
    });

    it("Autoplay is a switch, on by default, stored per browser", async () => {
      const { user } = await open();
      const panel = await settings(user);
      const sw = within(panel).getByRole("switch", { name: "Autoplay" });
      expect(sw.getAttribute("aria-checked")).toBe("true");
      await user.click(sw);
      expect(sw.getAttribute("aria-checked")).toBe("false");
      expect(localStorage.getItem("yomi.autoplay")).toBe("off");
      await user.keyboard(" ");
      expect(sw.getAttribute("aria-checked")).toBe("true");
      expect(localStorage.getItem("yomi.autoplay")).toBe("on");
    });

    it("Play trailers automatically is a switch, on by default, stored per browser", async () => {
      const { user } = await open();
      const panel = await settings(user);
      const sw = within(panel).getByRole("switch", { name: "Play trailers automatically" });
      expect(sw.getAttribute("aria-checked")).toBe("true");
      await user.click(sw);
      expect(sw.getAttribute("aria-checked")).toBe("false");
      expect(localStorage.getItem("yomi.trailerAutoplay")).toBe("off");
      await user.click(sw);
      expect(localStorage.getItem("yomi.trailerAutoplay")).toBe("on");
    });

    it("shows the playback info", async () => {
      const { user } = await open();
      const panel = await settings(user);
      expect(within(panel).getByText("PLAYBACK INFO")).toBeTruthy();
      const info = within(panel).getByText("Method").parentElement as HTMLElement;
      expect(info.textContent).toBe("MethodAudio converted by the serverVideoOriginalAudioAAC, StereoSubtitlesText");
    });
  });

  it("shows the error and a retry for a failed playback", async () => {
    const user = userEvent.setup();
    const { playbacks } = mount("/watch/5?t=0", { 5: episode(5) });
    await waitFor(() => expect(playbacks[0]?.state().kind).toBe("playing"));
    playbacks[0].setPosition(42);
    playbacks[0].setState({ kind: "failed", code: "cannot_play" });
    expect(await screen.findByText(errorText("cannot_play"))).toBeTruthy();
    expect(screen.getByRole("button", { name: "Back" })).toBeTruthy();
    await user.click(screen.getByRole("button", { name: "Try again" }));
    expect(playbacks[0].start).toHaveBeenLastCalledWith(5, 42, { skipRecap: false });
  });

  it("hands an unauthorized playback to the session", async () => {
    const { playbacks, session } = mount("/watch/5?t=0", { 5: episode(5) });
    await waitFor(() => expect(playbacks[0]?.state().kind).toBe("playing"));
    playbacks[0].setPosition(42);
    playbacks[0].setState({ kind: "failed", code: "unauthorized" });
    await waitFor(() => expect(session.handleAuthError).toHaveBeenCalled());
    await waitFor(() => expect(window.location.search).toBe("?t=42"));
  });

  it('shows "This browser can\'t play video" when canPlayHere is false', async () => {
    const { makePlayback } = mount("/watch/5?t=0", { 5: episode(5) }, { canPlay: false });
    expect(await screen.findByText("This browser can't play video")).toBeTruthy();
    expect(makePlayback).not.toHaveBeenCalled();
  });

  describe("isTopCue", () => {
    it("is top at or above the middle, or on a line counted from the top", () => {
      expect(isTopCue({ line: 0, snapToLines: true })).toBe(true);
      expect(isTopCue({ line: 3, snapToLines: true })).toBe(true);
      expect(isTopCue({ line: -1, snapToLines: true })).toBe(false);
      expect(isTopCue({ line: 0, snapToLines: false })).toBe(true);
      expect(isTopCue({ line: 50, snapToLines: false })).toBe(true);
      expect(isTopCue({ line: 51, snapToLines: false })).toBe(false);
      expect(isTopCue({ line: 90, snapToLines: false })).toBe(false);
      expect(isTopCue({ line: "auto", snapToLines: true })).toBe(false);
    });
  });

  describe("a cue at the top", () => {
    function fakeTracks() {
      const track = Object.assign(new EventTarget(), { mode: "showing", activeCues: [] as { line: number | "auto"; snapToLines: boolean }[] });
      const list = Object.assign(new EventTarget(), { 0: track, length: 1 });
      Object.defineProperty(HTMLMediaElement.prototype, "textTracks", { configurable: true, get: () => list });
      return track;
    }
    afterEach(() => {
      delete (HTMLMediaElement.prototype as { textTracks?: unknown }).textTracks;
    });

    it("turns off the lift of the cues while an active cue is at the top, and back on for auto", async () => {
      const track = fakeTracks();
      const { makePlayback } = mount("/watch/5?t=0", { 5: episode(5) });
      await waitFor(() => expect(makePlayback).toHaveBeenCalled());
      const player = makePlayback.mock.calls[0][0].parentElement!;
      expect(player.classList.contains("pl-cue-top")).toBe(false);
      track.activeCues = [{ line: 0, snapToLines: true }];
      track.dispatchEvent(new Event("cuechange"));
      await waitFor(() => expect(player.classList.contains("pl-cue-top")).toBe(true));
      track.activeCues = [{ line: "auto", snapToLines: true }];
      track.dispatchEvent(new Event("cuechange"));
      await waitFor(() => expect(player.classList.contains("pl-cue-top")).toBe(false));
    });

    it("keeps the lift for a cue placed low in the picture", async () => {
      const track = fakeTracks();
      const { makePlayback } = mount("/watch/5?t=0", { 5: episode(5) });
      await waitFor(() => expect(makePlayback).toHaveBeenCalled());
      const player = makePlayback.mock.calls[0][0].parentElement!;
      track.activeCues = [{ line: 0, snapToLines: true }];
      track.dispatchEvent(new Event("cuechange"));
      await waitFor(() => expect(player.classList.contains("pl-cue-top")).toBe(true));
      track.activeCues = [{ line: 90, snapToLines: false }];
      track.dispatchEvent(new Event("cuechange"));
      await waitFor(() => expect(player.classList.contains("pl-cue-top")).toBe(false));
      track.activeCues = [{ line: 0, snapToLines: true }];
      track.dispatchEvent(new Event("cuechange"));
      await waitFor(() => expect(player.classList.contains("pl-cue-top")).toBe(true));
      track.activeCues = [{ line: -1, snapToLines: true }];
      track.dispatchEvent(new Event("cuechange"));
      await waitFor(() => expect(player.classList.contains("pl-cue-top")).toBe(false));
    });

    it("clears when the track is switched off", async () => {
      const track = fakeTracks();
      const { makePlayback } = mount("/watch/5?t=0", { 5: episode(5) });
      await waitFor(() => expect(makePlayback).toHaveBeenCalled());
      const player = makePlayback.mock.calls[0][0].parentElement!;
      track.activeCues = [{ line: 0, snapToLines: true }];
      track.dispatchEvent(new Event("cuechange"));
      await waitFor(() => expect(player.classList.contains("pl-cue-top")).toBe(true));
      track.mode = "disabled";
      (HTMLMediaElement.prototype.textTracks as unknown as EventTarget).dispatchEvent(new Event("change"));
      await waitFor(() => expect(player.classList.contains("pl-cue-top")).toBe(false));
    });
  });

  it("stops the playback when leaving", async () => {
    const user = userEvent.setup();
    const { playbacks } = mount("/watch/5?t=0", { 5: episode(5) });
    await waitFor(() => expect(playbacks[0]?.state().kind).toBe("playing"));
    await user.click(screen.getByRole("button", { name: "Back" }));
    await screen.findByTestId("elsewhere");
    expect(playbacks[0].stop).toHaveBeenCalledTimes(1);
  });

  it("stops the playback on pagehide", async () => {
    const { playbacks } = mount("/watch/5?t=0", { 5: episode(5) });
    await waitFor(() => expect(playbacks[0]?.state().kind).toBe("playing"));
    window.dispatchEvent(new Event("pagehide"));
    expect(playbacks[0].stop).toHaveBeenCalledTimes(1);
  });

  it("the cast button is disabled", async () => {
    mount("/watch/5?t=0", { 5: episode(5) });
    const cast = await screen.findByRole("button", { name: "Cast to TV" });
    expect(cast.getAttribute("aria-disabled")).toBe("true");
    expect(cast.getAttribute("title")).toBe("Casting isn't available yet");
  });
});
