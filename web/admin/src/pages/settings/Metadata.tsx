// Settings → Metadata: where the TMDB key for covers and descriptions comes
// from (read-only; the key itself is set up under Providers).
import { createSignal, onMount, Show } from "solid-js";
import { A } from "@solidjs/router";
import { api, ApiError, toApiError } from "../../api/client";
import type { Provider } from "../../api/types";
import Button from "../../components/Button";
import ErrorText from "../../components/ErrorText";
import PageLoading from "../../components/PageLoading";
import { errorText, t } from "../../i18n";
import AppPage from "../AppPage";

export default function Metadata() {
  const [tmdb, setTmdb] = createSignal<Provider>();
  const [loadError, setLoadError] = createSignal<ApiError>();

  async function load() {
    setLoadError(undefined);
    try {
      setTmdb((await api<Provider[]>("GET", "/providers")).find((p) => p.id === "tmdb"));
    } catch (e) {
      setLoadError(toApiError(e));
    }
  }
  onMount(() => void load());

  return (
    <AppPage nav="settings" section="metadata">
      <header class="page-header">
        <h1 id="settings-page-title" tabindex="-1">
          {t("nav.settings.metadata")}
        </h1>
      </header>

      <Show when={loadError()}>
        {(e) => (
          <div class="form-actions">
            <ErrorText>{errorText(e())}</ErrorText>
            <Button size="sm" onClick={() => void load()}>
              {t("common.retry")}
            </Button>
          </div>
        )}
      </Show>
      <Show when={!tmdb() && !loadError()}>
        <PageLoading />
      </Show>

      <Show when={tmdb()}>
        {(p) => (
          <div class="settings-form">
            <section class="card" aria-labelledby="settings-tmdb">
              <h2 id="settings-tmdb">{t("settings.tmdbTitle")}</h2>
              <p class="settings-note">{t(`providers.keySource.${p().keySource || "none"}`)}</p>
              <p class="settings-note">
                <A href="/settings/providers">{t("providers.manage")}</A>
              </p>
              <p class="settings-attribution">{t("settings.tmdbAttribution")}</p>
            </section>
          </div>
        )}
      </Show>
    </AppPage>
  );
}
