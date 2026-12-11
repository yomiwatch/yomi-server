// Settings → Providers: every source Yomi uses, one card per kind (Metadata,
// Subtitles, Segments). A card lists the providers added, each with its state,
// "Set up" (its dialog) and "Remove" (after a question, not for TMDB), and an
// "Add provider" menu with those not added yet. Every action is saved at once
// (POST/DELETE/PUT /providers/{id}), so the page has no save bar.
import { createSignal, For, onMount, Show } from "solid-js";
import { api, ApiError, toApiError } from "../../api/client";
import type { Provider, ProviderKind } from "../../api/types";
import Button from "../../components/Button";
import ConfirmDialog from "../../components/ConfirmDialog";
import ErrorText from "../../components/ErrorText";
import MenuButton from "../../components/MenuButton";
import PageLoading from "../../components/PageLoading";
import ProviderDialog from "../../components/ProviderDialog";
import { providerState } from "../../components/ProviderList";
import { createAction } from "../../forms";
import { errorText, t } from "../../i18n";
import AppPage from "../AppPage";

/** The kinds in the order of the cards. */
const kinds: ProviderKind[] = ["metadata", "subtitles", "segments"];

/** The state of a provider in its row (TMDB: where its key comes from). */
function rowState(p: Provider): string {
  if (p.id === "tmdb" && p.available) return t(`providers.keySource.${p.keySource || "none"}`);
  return providerState(p);
}

export default function Providers() {
  const [list, setList] = createSignal<Provider[]>();
  const [loadError, setLoadError] = createSignal<ApiError>();
  // The provider whose Set up dialog is open, and the one asked about removing (ids).
  const [setUp, setSetUp] = createSignal<string>();
  const [removing, setRemoving] = createSignal<Provider>();

  async function load() {
    setLoadError(undefined);
    try {
      setList(await api<Provider[]>("GET", "/providers"));
    } catch (e) {
      setLoadError(toApiError(e));
    }
  }
  onMount(() => void load());

  /** The list with this provider as the server has it now. */
  const replace = (p: Provider) => setList((l) => l?.map((x) => (x.id === p.id ? p : x)));
  const byId = (id: string) => list()?.find((p) => p.id === id);

  const add = createAction(async (id: string) => {
    const p = await api<Provider>("POST", `/providers/${id}`);
    replace(p);
    if (!p.configured && p.fields.length > 0) setSetUp(p.id);
    return p;
  });

  const remove = createAction(async (p: Provider) => {
    await api<void>("DELETE", `/providers/${p.id}`);
    setList(await api<Provider[]>("GET", "/providers")); // its fields are empty now
    setRemoving(undefined);
  });

  return (
    <AppPage nav="settings" section="providers">
      <header class="page-header">
        <h1 id="settings-page-title" tabindex="-1">
          {t("nav.settings.providers")}
        </h1>
      </header>
      <p class="settings-note">{t("providers.intro")}</p>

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
      <Show when={!list() && !loadError()}>
        <PageLoading />
      </Show>

      <Show when={list()}>
        {(all) => (
          <div class="settings-form">
            <For each={kinds}>
              {(kind) => {
                const headingId = `providers-${kind}`;
                const ofKind = () => all().filter((p) => p.kind === kind);
                const added = () => ofKind().filter((p) => p.added);
                const kindName = () => t(`providers.kind.${kind}`);
                return (
                  <section class="card" aria-labelledby={headingId}>
                    <h2 id={headingId}>{kindName()}</h2>
                    <Show
                      when={added().length > 0}
                      fallback={<p class="field-hint">{t("providers.none", { kind: kindName().toLowerCase() })}</p>}
                    >
                      <ul class="provider-list">
                        <For each={added()}>
                          {(p) => (
                            <li class="provider-row">
                              <div class="provider-text">
                                <span class="provider-name" id={`provider-${p.id}`}>
                                  {p.name}
                                </span>
                                <span class="field-hint">{rowState(p)}</span>
                                <Show when={p.id === "theintrodb"}>
                                  <span class="field-hint">
                                    {t("segments.credit")}{" "}
                                    <a href="https://theintrodb.org" target="_blank" rel="noreferrer">
                                      theintrodb.org
                                    </a>
                                  </span>
                                </Show>
                              </div>
                              <Button size="sm" aria-describedby={`provider-${p.id}`} onClick={() => setSetUp(p.id)}>
                                {t("subprovider.setUp")}
                              </Button>
                              <Show when={p.removable}>
                                <Button
                                  size="sm"
                                  variant="danger"
                                  aria-label={t("providers.removeAria", { name: p.name })}
                                  onClick={() => {
                                    remove.reset();
                                    setRemoving(p);
                                  }}
                                >
                                  {t("providers.remove")}
                                </Button>
                              </Show>
                            </li>
                          )}
                        </For>
                      </ul>
                    </Show>
                    <Show when={ofKind().some((p) => !p.added)}>
                      <div>
                        <MenuButton
                          label={t("providers.add")}
                          items={ofKind()
                            .filter((p) => !p.added)
                            .map((p) => ({ label: p.name, onSelect: () => void add.run(p.id) }))}
                        />
                      </div>
                    </Show>
                  </section>
                );
              }}
            </For>
            <ErrorText>{add.error() && errorText(add.error()!)}</ErrorText>
          </div>
        )}
      </Show>

      <Show when={byId(setUp() ?? "")}>
        {(p) => (
          <ProviderDialog
            provider={p()}
            onClose={() => setSetUp(undefined)}
            onSaved={(updated) => {
              replace(updated);
              setSetUp(undefined);
            }}
            onChanged={replace}
          />
        )}
      </Show>
      <ConfirmDialog
        open={!!removing()}
        title={t("providers.removeTitle")}
        message={removing() ? t("providers.removeMessage", { name: removing()!.name, kind: t(`providers.kind.${removing()!.kind}`).toLowerCase() }) : ""}
        confirmLabel={t("providers.remove")}
        danger
        busy={remove.pending()}
        error={remove.error() && errorText(remove.error()!)}
        onConfirm={() => void remove.run(removing()!)}
        onClose={() => setRemoving(undefined)}
      />
    </AppPage>
  );
}
