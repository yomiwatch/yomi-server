// Settings → Metadata: where the TMDB key for covers and descriptions comes
// from (read-only; the key itself is set up under Providers), and whether
// titles play trailers at all (PUT /settings {trailers}).
import { createSignal, createUniqueId, onMount, Show } from "solid-js";
import { A } from "@solidjs/router";
import { api, ApiError, toApiError } from "../../api/client";
import type { Provider } from "../../api/types";
import Button from "../../components/Button";
import ErrorText from "../../components/ErrorText";
import Switch from "../../components/Switch";
import { errorText, t } from "../../i18n";
import { createSettingsForm } from "../../settingsForm";
import SettingsPage, { createPageFocus, createSaveErrors } from "./SettingsPage";

/** The PUT /settings body of this page: only the fields that changed. */
interface MetadataChanges {
  trailers?: boolean;
}

export default function Metadata() {
  const [tmdb, setTmdb] = createSignal<Provider>();
  const [providersError, setProvidersError] = createSignal<ApiError>();
  const [trailers, setTrailers] = createSignal(true);
  const trailersId = createUniqueId();
  const focus = createPageFocus();

  const form = createSettingsForm<MetadataChanges>({
    fill(s) {
      setTrailers(s.trailers !== false);
    },
    changes(s) {
      const c: MetadataChanges = {};
      if (trailers() !== (s.trailers !== false)) c.trailers = trailers();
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
            <div class="settings-row">
              <Switch id={trailersId} labelledBy={`${trailersId}-text`} checked={trailers()} onChange={setTrailers} />
              <span id={`${trailersId}-text`}>{t("settings.playTrailers")}</span>
            </div>
          </section>
        </>
      )}
    </SettingsPage>
  );
}
