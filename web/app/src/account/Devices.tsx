import { createResource, createSignal, For, Show, type JSX } from "solid-js";
import type { WebDevice } from "../api/types";
import { t } from "../i18n";
import { useSession } from "../state/session";
import { ConfirmDialog } from "../ui/ConfirmDialog";
import { ErrorText, failureText } from "../ui/ErrorText";
import { Button } from "../ui/Button";

const DAY = 86_400_000;

/** "today", "yesterday" or "3 days ago", by calendar day; "" when the time is unreadable. */
function lastSeenText(iso: string): string {
  const seen = new Date(iso);
  if (Number.isNaN(seen.getTime())) return "";
  const midnight = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();
  const days = Math.max(0, Math.round((midnight(new Date()) - midnight(seen)) / DAY));
  if (days === 0) return t("devices.today");
  if (days === 1) return t("devices.yesterday");
  return t("devices.daysAgo", { n: days });
}

export default function Devices(): JSX.Element {
  const session = useSession();
  const guarded = <T,>(p: Promise<T>) =>
    p.catch((e: unknown) => {
      session.handleAuthError(e);
      throw e;
    });
  const [devices, { refetch }] = createResource(() => guarded(session.web.devices()).then((r) => r.devices));
  // The profile names for the lock select: only a manager has TVs to lock.
  const [household] = createResource(
    // Reading an errored resource throws, so only look at a loaded list.
    () => devices.state === "ready" && devices()?.some((d) => d.canLock) === true,
    () => guarded(session.web.household()),
  );
  const [asking, setAsking] = createSignal<WebDevice | null>(null);
  const [problem, setProblem] = createSignal<string | null>(null);

  const profileName = (id: number) => session.server()?.profiles.find((p) => p.id === id)?.name ?? "";

  function info(d: WebDevice): string {
    const parts: string[] = [d.kind === "tv" ? t("devices.tv") : t("devices.browser")];
    if (d.kind === "tv") parts.push(d.lockedProfileId === null ? t("devices.allProfiles") : t("devices.lockedTo", { name: profileName(d.lockedProfileId) }));
    else if (d.current) parts.push(t("devices.thisDevice"));
    else if (d.username) parts.push(d.username);
    if (!(d.kind === "browser" && d.current)) {
      const when = lastSeenText(d.lastSeen);
      if (when) parts.push(t("devices.lastUsed", { when }));
    }
    return parts.join(" · ");
  }

  async function unpair(d: WebDevice) {
    try {
      await session.web.removeDevice(d.id);
    } catch (e) {
      session.handleAuthError(e);
      throw e;
    }
    // Removing the browser in use ends its session.
    if (d.current) await session.signOut();
    else void refetch();
  }

  async function lock(d: WebDevice, value: string) {
    setProblem(null);
    try {
      await session.web.lockDevice(d.id, value === "" ? null : Number(value));
    } catch (e) {
      if (!session.handleAuthError(e)) setProblem(failureText(e));
    }
    void refetch();
  }

  return (
    <section class="account-page">
      <h1>{t("devices.title")}</h1>
      <ErrorText message={problem()} />
      <Show when={!devices.error} fallback={<LoadFailed error={devices.error} retry={() => void refetch()} />}>
        <Show when={devices()} fallback={<p aria-busy="true">{t("app.loading")}</p>}>
          {(list) => (
            <Show when={list().length > 0} fallback={<p class="account-empty">{t("devices.empty")}</p>}>
              <ul class="device-list">
                <For each={list()}>
                  {(d) => (
                    <li class="device">
                      <span class="device-icon" aria-hidden="true">
                        <svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
                          <path d={d.kind === "tv" ? "M4 4h16a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2zM8 21h8M12 17v4" : "M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18zM3 12h18M12 3c2.5 2.5 3.8 5.5 3.8 9s-1.3 6.5-3.8 9c-2.5-2.5-3.8-5.5-3.8-9S9.5 5.5 12 3z"} />
                        </svg>
                      </span>
                      <div class="device-text">
                        <span class="device-name">{d.name}</span>
                        <span class="device-info">{info(d)}</span>
                      </div>
                      <Show when={d.canLock && household.error}>
                        <ErrorText message={failureText(household.error)} />
                      </Show>
                      <Show when={d.canLock && household.state === "ready" && household()}>
                        {(h) => (
                          <select
                            class="input device-lock"
                            aria-label={t("devices.lockLabel", { name: d.name })}
                            onChange={(e) => void lock(d, e.currentTarget.value)}
                          >
                            <option value="" selected={d.lockedProfileId === null}>
                              {t("devices.allProfilesOption")}
                            </option>
                            <For each={h().profiles}>
                              {(p) => (
                                <option value={String(p.id)} selected={d.lockedProfileId === p.id}>
                                  {p.name}
                                </option>
                              )}
                            </For>
                          </select>
                        )}
                      </Show>
                      <Show when={d.canRemove}>
                        <Button variant="outline" aria-label={t("devices.unpairNamed", { name: d.name })} onClick={() => setAsking(d)}>
                          {t("devices.unpair")}
                        </Button>
                      </Show>
                    </li>
                  )}
                </For>
              </ul>
            </Show>
          )}
        </Show>
      </Show>
      <Show when={asking()}>
        {(d) => (
          <ConfirmDialog
            title={t("devices.unpairTitle")}
            body={d().current ? t("devices.unpairThisBody") : t("devices.unpairBody", { name: d().name })}
            confirmLabel={t("devices.unpair")}
            danger
            onConfirm={() => unpair(d())}
            onClose={() => setAsking(null)}
          />
        )}
      </Show>
    </section>
  );
}

function LoadFailed(props: { error: unknown; retry: () => void }): JSX.Element {
  return (
    <div class="account-failed">
      <ErrorText message={failureText(props.error)} />
      <Button variant="outline" onClick={props.retry}>
        {t("common.retry")}
      </Button>
    </div>
  );
}
