// Settings → Metadata: where the TMDB key for covers and descriptions comes
// from (read-only; the key itself is set up under Providers), and whether
// titles play trailers at all (PUT /settings {trailers}).
import { createSignal, createUniqueId, onMount, Show } from "solid-js";
import { A } from "@solidjs/router";
import { api, ApiError, toApiError } from "../../api/client";
import type { Provider, TrailersMode } from "../../api/types";
import Button from "../../components/Button";
import ErrorText from "../../components/ErrorText";
import Select from "../../components/Select";
import { errorText, t } from "../../i18n";
import { createSettingsForm } from "../../settingsForm";
import SettingsPage, { createPageFocus, createSaveErrors } from "./SettingsPage";

/** The PUT /settings body of this page: only the fields that changed. */
interface MetadataChanges {
  trailers?: TrailersMode;
}

export default function Metadata() {
  const [tmdb, setTmdb] = createSignal<Provider>();
  const [providersError, setProvidersError] = createSignal<ApiError>();
  const [trailers, setTrailers] = createSignal<TrailersMode>("auto");
  const trailersId = createUniqueId();
  const focus = createPageFocus();

  const form = createSettingsForm<MetadataChanges>({
    fill(s) {
      setTrailers(s.trailers ?? "auto");
    },
    changes(s) {
      const c: MetadataChanges = {};
      if (trailers() !== (s.trailers ?? "auto")) c.trailers = trailers();
      return c;
    },
    focusAfterDiscard: focus.afterDiscard,
  });
  const errors = createSaveErrors(form, {}, () => false);

  async function loadProviders() {
    setProvidersError(undefined);
    try {
      setTmdb((await api<Provider[]>("GET", "/providers")).find((p) => p.id === "tmdb"));
    } catch (e) {
      setProvidersError(toApiError(e));
    }
  }
  onMount(() => void loadProviders());

  return (
    <SettingsPage section="metadata" form={form} focus={focus} barError={errors.bar()}>
      {() => (
        <>
          <Show when={providersError()}>
            {(e) => (
              <div class="form-actions">
                <ErrorText>{errorText(e())}</ErrorText>
                <Button size="sm" onClick={() => void loadProviders()}>
                  {t("common.retry")}
                </Button>
              </div>
            )}
          </Show>
          <Show when={tmdb()}>
            {(p) => (
              <section class="card" aria-labelledby="settings-tmdb">
                <h2 id="settings-tmdb">{t("settings.tmdbTitle")}</h2>
                <p class="settings-note">{t(`providers.keySource.${p().keySource || "none"}`)}</p>
                <p class="settings-note">
                  <A href="/settings/providers">{t("providers.manage")}</A>
                </p>
                <p class="settings-attribution">{t("settings.tmdbAttribution")}</p>
              </section>
            )}
          </Show>

          <section class="card" aria-labelledby="settings-trailers">
            <h2 id="settings-trailers">{t("settings.trailers")}</h2>
            <Select
              id={trailersId}
              label={t("settings.playTrailers")}
              value={trailers()}
              options={[
                { value: "auto", label: t("settings.trailersAuto") },
                { value: "button", label: t("settings.trailersButton") },
                { value: "off", label: t("settings.trailersOff") },
              ]}
              onChange={(v) => setTrailers(v as TrailersMode)}
            />
          </section>
        </>
      )}
    </SettingsPage>
  );
}
