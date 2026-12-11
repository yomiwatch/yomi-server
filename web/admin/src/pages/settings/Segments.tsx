// Settings → Segments: the sources of intro, recap and credits timestamps
// (the chapters in the file, audio analysis and the segment providers added), on or off and
// in the order they are used, with how many files have segments. One Save
// bar: the order and switches go with PUT /segments/sources. Adding and
// setting up providers is done under Settings → Providers (linked here).
import { A } from "@solidjs/router";
import { createSignal, onMount, Show } from "solid-js";
import { api, ApiError, toApiError } from "../../api/client";
import type { SegmentSource, SegmentStatus, SubtitleProvider } from "../../api/types";
import Button from "../../components/Button";
import ErrorText from "../../components/ErrorText";
import ProviderList from "../../components/ProviderList";
import { errorText, lang, t } from "../../i18n";
import { createSettingsForm } from "../../settingsForm";
import SettingsPage, { createPageFocus, createSaveErrors } from "./SettingsPage";

export default function Segments() {
  const [sources, setSources] = createSignal<SegmentSource[]>();
  const [sourcesError, setSourcesError] = createSignal<ApiError>();
  const [order, setOrder] = createSignal<string[]>([]);
  const [enabled, setEnabled] = createSignal<Record<string, boolean>>({});
  const [status, setStatus] = createSignal<SegmentStatus>();
  const focus = createPageFocus();

  function reset() {
    const list = sources() ?? [];
    setOrder(list.map((s) => s.id));
    setEnabled(Object.fromEntries(list.map((s) => [s.id, s.enabled])));
  }

  /** The switches that differ from the saved ones. */
  function changedSwitches(): Record<string, boolean> {
    const out: Record<string, boolean> = {};
    for (const s of sources() ?? []) {
      const on = enabled()[s.id] ?? s.enabled;
      if (on !== s.enabled) out[s.id] = on;
    }
    return out;
  }

  const dirty = () => {
    const list = sources();
    if (!list) return false;
    return order().join() !== list.map((s) => s.id).join() || Object.keys(changedSwitches()).length > 0;
  };

  const form = createSettingsForm<Record<string, never>>({
    fill() {},
    changes: () => ({}),
    focusAfterDiscard: focus.afterDiscard,
    extra: {
      dirty,
      async save() {
        setSources(await api<SegmentSource[]>("PUT", "/segments/sources", { order: order(), enabled: changedSwitches() }));
        reset();
        void loadStatus();
      },
      discard: reset,
    },
  });
  const errors = createSaveErrors(form, {}, () => false);

  async function loadSources() {
    setSourcesError(undefined);
    try {
      setSources(await api<SegmentSource[]>("GET", "/segments/sources"));
      reset();
    } catch (e) {
      setSourcesError(toApiError(e));
    }
  }

  async function loadStatus() {
    try {
      setStatus(await api<SegmentStatus>("GET", "/segments/status"));
    } catch {
      setStatus(undefined); // segments_off (no segment worker): the status stays away
    }
  }

  onMount(() => {
    void loadSources();
    void loadStatus();
  });

  /** The name of a source: chapters and audio are Yomi's own, translated; a provider keeps its name. */
  const sourceName = (s: SegmentSource) =>
    s.id === "chapters" ? t("segments.chapters") : s.id === "audio" ? t("segments.audio") : s.name;

  const audio = () => sources()?.find((s) => s.id === "audio");

  /** A source in the shape of the provider list's rows, with the switch as typed. */
  const provider = (id: string): SubtitleProvider => {
    const s = sources()!.find((x) => x.id === id)!;
    return { id, name: sourceName(s), enabled: enabled()[id] ?? s.enabled, available: s.available !== false, configured: true, quota: false, remaining: null };
  };

  function move(id: string, by: -1 | 1) {
    const ids = [...order()];
    const i = ids.indexOf(id);
    const j = i + by;
    if (i < 0 || j < 0 || j >= ids.length) return;
    [ids[i], ids[j]] = [ids[j], ids[i]];
    setOrder(ids);
  }

  const number = (n: number) => n.toLocaleString(lang());
  const countsText = () => {
    const st = status();
    if (!st) return undefined;
    const counts = t("segments.counts", { n: number(st.withSegments), total: number(st.files) });
    return st.queued > 0 ? `${counts} · ${t("segments.waiting", { n: number(st.queued) })}` : counts;
  };
  const audioCountsText = () => {
    const st = status();
    if (!st || !st.audioAvailable || !(enabled().audio ?? audio()?.enabled)) return undefined;
    return t("segments.audioCounts", { n: number(st.audioChecked), total: number(st.audioTotal) });
  };
  const stoppedText = () => {
    const until = status()?.stoppedUntil;
    if (!until) return undefined;
    // The time of day; with the date when that is not today.
    const at = new Date(until * 1000);
    const today = at.toDateString() === new Date().toDateString();
    const when = new Intl.DateTimeFormat(lang(), today ? { timeStyle: "short" } : { dateStyle: "medium", timeStyle: "short" }).format(at);
    return t("segments.stopped", { when });
  };

  return (
    <SettingsPage section="segments" form={form} focus={focus} barError={errors.bar()}>
      {() => (
        <>
          <section class="card" aria-labelledby="settings-seg-sources">
            <h2 id="settings-seg-sources">{t("segments.sources")}</h2>
            <p class="settings-note">{t("segments.intro")}</p>
            <Show when={sourcesError()}>
              {(e) => (
                <div class="form-actions">
                  <ErrorText>{errorText(e())}</ErrorText>
                  <Button size="sm" onClick={() => void loadSources()}>
                    {t("common.retry")}
                  </Button>
                </div>
              )}
            </Show>
            <Show when={sources()}>
              {(list) => (
                <Show when={list().length > 0} fallback={<p class="field-hint">{t("segments.none")}</p>}>
                  <ProviderList
                    order={order()}
                    provider={provider}
                    onToggle={(id, on) => setEnabled({ ...enabled(), [id]: on })}
                    onMove={move}
                  />
                </Show>
              )}
            </Show>
            <Show when={audio()}>
              {(a) => (
                <>
                  <p class="field-hint">{t("segments.audioHint")}</p>
                  <Show when={!a().available}>
                    <p class="field-hint">{t("segments.audioUnavailable")}</p>
                  </Show>
                </>
              )}
            </Show>
            <p class="settings-note">
              <A href="/settings/providers">{t("providers.manage")}</A>
            </p>
          </section>

          <Show when={status()}>
            <section class="card" aria-labelledby="settings-seg-status">
              <h2 id="settings-seg-status">{t("segments.status")}</h2>
              <p class="settings-note" role="status">
                {countsText()}
              </p>
              <Show when={audioCountsText()}>{(txt) => <p class="settings-note">{txt()}</p>}</Show>
              <Show when={stoppedText()}>{(txt) => <p class="settings-note">{txt()}</p>}</Show>
            </section>
          </Show>

          <p class="settings-note">
            {t("segments.credit")} <a href="https://theintrodb.org" target="_blank" rel="noreferrer">TheIntroDB (theintrodb.org)</a>
          </p>
        </>
      )}
    </SettingsPage>
  );
}
