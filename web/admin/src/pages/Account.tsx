// My account (canvas "BeheerAccount"): who you are, change your password,
// where you are signed in, the UI language and signing out.
import { createSignal, For, onMount, Show } from "solid-js";
import { api, ApiError, toApiError } from "../api/client";
import type { Session } from "../api/types";
import { auth, signOut } from "../auth";
import Button from "../components/Button";
import ConfirmDialog from "../components/ConfirmDialog";
import ErrorText from "../components/ErrorText";
import Select from "../components/Select";
import Spinner from "../components/Spinner";
import { createAction } from "../forms";
import { errorText, lang, setLang, t, tParts, type Lang } from "../i18n";
import { cachedQuery, fetchQuery, registerPrefetch } from "../queries";
import AppPage, { currentUsername } from "./AppPage";
import PasswordChangeForm from "./PasswordChangeForm";

/** "Chrome on Mac" from a User-Agent header (browser and OS are names, not translated). */
export function describeUserAgent(ua: string): string {
  const browser = /Edg(e|A|iOS)?\//.test(ua)
    ? "Edge"
    : /OPR\//.test(ua)
      ? "Opera"
      : /Firefox\/|FxiOS\//.test(ua)
        ? "Firefox"
        : /Chrome\/|CriOS\//.test(ua)
          ? "Chrome"
          : /Safari\//.test(ua)
            ? "Safari"
            : "";
  const os = /iPhone/.test(ua)
    ? "iPhone"
    : /iPad/.test(ua)
      ? "iPad"
      : /Android/.test(ua)
        ? "Android"
        : /CrOS/.test(ua)
          ? "ChromeOS"
          : /Mac OS X|Macintosh/.test(ua)
            ? "Mac"
            : /Windows/.test(ua)
              ? "Windows"
              : /Linux/.test(ua)
                ? "Linux"
                : "";
  if (browser && os) return t("account.agent", { browser, os });
  return browser || os || t("account.unknownAgent");
}

function formatDate(iso: string, withTime: boolean): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  return new Intl.DateTimeFormat(lang(), withTime ? { dateStyle: "medium", timeStyle: "short" } : { dateStyle: "long" }).format(d);
}

const languages: { value: Lang; key: string }[] = [
  { value: "en", key: "account.languageEnglish" },
  { value: "nl", key: "account.languageDutch" },
];

registerPrefetch("/account", ["/me/sessions"]);

export default function Account() {
  // Shown at once when kept from an earlier visit, refreshed on mount.
  const [sessions, setSessions] = createSignal<Session[] | undefined>(cachedQuery<Session[]>("/me/sessions"));
  const [loadError, setLoadError] = createSignal<ApiError>();
  const [confirmOpen, setConfirmOpen] = createSignal(false);
  // The other session to sign out, while its confirmation is open.
  const [ending, setEnding] = createSignal<{ id: number; name: string }>();

  async function load() {
    setLoadError(undefined);
    try {
      setSessions(await fetchQuery<Session[]>("/me/sessions"));
    } catch (e) {
      setLoadError(toApiError(e));
    }
  }
  onMount(() => void load());

  const endOne = createAction((id: number) => api<void>("DELETE", `/me/sessions/${id}`));
  const endOthers = createAction(() => api<void>("DELETE", "/me/sessions?others=true"));
  const others = () => (sessions() ?? []).filter((s) => !s.current);

  async function signOutSession() {
    const s = ending();
    if (!s) return;
    await endOne.run(s.id);
    const err = endOne.error();
    // Already gone is as good as signed out.
    if (err && err.code !== "admin_session_not_found") return;
    closeEnding();
    await load();
  }

  function closeEnding() {
    setEnding(undefined);
    endOne.reset();
  }

  async function signOutOthers() {
    await endOthers.run();
    if (endOthers.error()) return;
    setConfirmOpen(false);
    await load();
  }

  const createdAt = () => {
    const s = auth();
    return s.status === "signedIn" ? formatDate(s.me.createdAt, false) : "";
  };

  return (
    <AppPage nav="account">
      <header class="account-header">
        <span class="avatar avatar-lg" aria-hidden="true">
          {currentUsername().charAt(0).toUpperCase()}
        </span>
        <div class="page-header-text">
          <h1>{t("account.title")}</h1>
          <p class="page-intro">
            <Show
              when={createdAt()}
              fallback={tParts("account.signedInAs", { name: <strong class="text-strong">{currentUsername()}</strong> })}
            >
              {tParts("account.signedInSince", { name: <strong class="text-strong">{currentUsername()}</strong>, date: createdAt() })}
            </Show>
          </p>
        </div>
      </header>

      <section class="card" aria-labelledby="account-password">
        <h2 id="account-password">{t("account.passwordTitle")}</h2>
        <PasswordChangeForm
          username={currentUsername()}
          currentLabel={t("password.current")}
          hint={t("password.hint")}
          onDone={() => void load()}
        />
      </section>

      <section class="card" aria-labelledby="account-sessions">
        <div class="section-header">
          <h2 id="account-sessions">{t("account.sessionsTitle")}</h2>
          <Show when={others().length > 0}>
            <Button size="sm" onClick={() => setConfirmOpen(true)}>
              {t("account.signOutOthers")}
            </Button>
          </Show>
        </div>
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
        <Show when={!sessions() && !loadError()}>
          <Spinner label />
        </Show>
        <Show when={sessions()}>
          {(list) => (
            <ul class="session-list">
              <For each={list()}>
                {(s) => {
                  // A function, so the text follows a language switch.
                  const name = () => describeUserAgent(s.userAgent);
                  return (
                    <li class="row">
                      <span class="row-main row-title">
                        <span>
                          {name()}
                          <Show when={s.current}>
                            {" "}
                            <span class="badge">{t("account.thisDevice")}</span>
                          </Show>
                        </span>
                      </span>
                      <span class="row-sub">
                        {s.current ? t("account.activeNow") : t("account.lastActive", { date: formatDate(s.lastSeenAt, true) })}
                      </span>
                      <Show when={!s.current}>
                        <Button
                          size="sm"
                          variant="danger"
                          aria-label={t("account.signOutSession", { name: name() })}
                          onClick={() => setEnding({ id: s.id, name: name() })}
                        >
                          {t("nav.signOut")}
                        </Button>
                      </Show>
                    </li>
                  );
                }}
              </For>
            </ul>
          )}
        </Show>
      </section>

      <section class="card" aria-labelledby="account-language">
        <h2 id="account-language">{t("account.languageTitle")}</h2>
        <Select
          class="field-narrow"
          label={t("account.language")}
          value={lang()}
          options={languages.map((l) => ({ value: l.value, label: t(l.key), lang: l.value }))}
          onChange={(v) => setLang(v as Lang)}
        />
      </section>

      <div>
        <Button variant="secondary" onClick={() => void signOut()}>
          {t("nav.signOut")}
        </Button>
      </div>

      <ConfirmDialog
        open={ending() !== undefined}
        title={t("account.signOutSessionTitle", { name: ending()?.name ?? "" })}
        message={t("account.signOutSessionMessage")}
        confirmLabel={t("nav.signOut")}
        danger
        busy={endOne.pending()}
        error={endOne.error() && errorText(endOne.error()!)}
        onConfirm={() => void signOutSession()}
        onClose={closeEnding}
      />

      <ConfirmDialog
        open={confirmOpen()}
        title={t("account.signOutOthersTitle")}
        message={t("account.signOutOthersMessage")}
        confirmLabel={t("account.signOutOthers")}
        danger
        busy={endOthers.pending()}
        error={endOthers.error() && errorText(endOthers.error()!)}
        onConfirm={() => void signOutOthers()}
        onClose={() => {
          setConfirmOpen(false);
          endOthers.reset();
        }}
      />
    </AppPage>
  );
}
