// First start, step 1: server name, the first
// administrator, and the language and region (prefilled from the browser,
// so nobody has to change them). On success the guard moves on to
// /setup/library.
import { createSignal, onMount, Show } from "solid-js";
import { api } from "../api/client";
import type { RatingSystem } from "../api/types";
import { completeSetup } from "../auth";
import AuthFrame from "../components/AuthFrame";
import Button from "../components/Button";
import ErrorText from "../components/ErrorText";
import Field from "../components/Field";
import Select from "../components/Select";
import { createAction } from "../forms";
import { errorText, lang, setLang, t, type Lang } from "../i18n";
import { browserLanguages, metadataLanguageOptions, suggestMetadataLanguage, suggestRatingCountry, uiLanguages } from "../locale";
import { countryName } from "../ratings";

/** Minimum password length (the server's rule for every account; docs/api.md `password_too_short`). */
const minPasswordLength = 10;

/** Client-side checks of a new password and its repeat; translated errors. */
function checkNewPassword(password: string, repeat: string): { password?: string; repeat?: string } {
  if (password.length < minPasswordLength) return { password: t("errors.password_too_short") };
  if (password !== repeat) return { repeat: t("password.mismatch") };
  return {};
}

// The suggested server name (the product name; not translated).
const defaultServerName = "Yomi";

// Server errors shown at a field; others go below the form.
const fieldOf: Record<string, "serverName" | "username" | "password" | "metadataLanguage" | "ratingCountry"> = {
  invalid_server_name: "serverName",
  invalid_username: "username",
  password_too_short: "password",
  password_too_long: "password",
  invalid_metadata_language: "metadataLanguage",
  invalid_rating_country: "ratingCountry",
};

export default function SetupAccount() {
  const [serverName, setServerName] = createSignal(defaultServerName);
  const [username, setUsername] = createSignal("");
  const [password, setPassword] = createSignal("");
  const [repeat, setRepeat] = createSignal("");
  const [checks, setChecks] = createSignal<{ password?: string; repeat?: string }>({});
  const [metadataLanguage, setMetadataLanguage] = createSignal(suggestMetadataLanguage(browserLanguages()));
  // The rating countries (GET /rating-systems, open before sign-in);
  // without them the select is left out and the server picks the country.
  const [systems, setSystems] = createSignal<RatingSystem[]>();
  const [ratingCountry, setRatingCountry] = createSignal("");
  onMount(() => {
    api<RatingSystem[]>("GET", "/rating-systems").then(
      (s) => {
        if (!Array.isArray(s) || s.length === 0) return;
        setSystems(s);
        setRatingCountry(suggestRatingCountry(browserLanguages(), s.map((x) => x.country)));
      },
      () => {},
    );
  });
  const action = createAction(completeSetup);

  const serverError = (field: string) => {
    const e = action.error();
    return e && fieldOf[e.code] === field ? errorText(e) : undefined;
  };
  const otherError = () => {
    const e = action.error();
    return e && !fieldOf[e.code] ? errorText(e) : undefined;
  };

  function submit(e: SubmitEvent) {
    e.preventDefault();
    const c = checkNewPassword(password(), repeat());
    setChecks(c);
    if (c.password || c.repeat) return;
    const country = systems() ? ratingCountry() : "";
    void action.run(serverName().trim(), username().trim(), password(), {
      language: lang(),
      metadataLanguage: metadataLanguage(),
      ...(country ? { ratingCountry: country } : {}),
    });
  }

  return (
    <AuthFrame step={1} wide title={t("setup.title")} intro={t("setup.intro")} note={t("setup.note")}>
      <form class="form auth-form" onSubmit={submit} novalidate>
        <Field
          label={t("setup.serverName")}
          hint={t("setup.serverNameHint")}
          required
          maxLength={64}
          value={serverName()}
          onInput={(e) => setServerName(e.currentTarget.value)}
          error={serverError("serverName")}
        />
        <hr class="divider" />
        <Field
          label={t("setup.username")}
          hint={t("setup.usernameHint")}
          autocomplete="username"
          autocapitalize="none"
          spellcheck={false}
          required
          maxLength={32}
          value={username()}
          onInput={(e) => setUsername(e.currentTarget.value)}
          error={serverError("username")}
        />
        <Field
          label={t("setup.password")}
          hint={t("setup.passwordHint")}
          type="password"
          autocomplete="new-password"
          required
          value={password()}
          onInput={(e) => setPassword(e.currentTarget.value)}
          error={checks().password ?? serverError("password")}
        />
        <Field
          label={t("setup.repeat")}
          type="password"
          autocomplete="new-password"
          required
          value={repeat()}
          onInput={(e) => setRepeat(e.currentTarget.value)}
          error={checks().repeat}
        />
        <hr class="divider" />
        <fieldset class="setup-region">
          <legend>{t("setup.region")}</legend>
          <Select
            label={t("setup.adminLanguage")}
            value={lang()}
            options={uiLanguages.map((l) => ({ value: l.value, label: t(l.key), lang: l.value }))}
            onChange={(v) => setLang(v as Lang)}
          />
          <Select
            label={t("settings.metadataLanguage")}
            hint={t("settings.metadataLanguageHint")}
            value={metadataLanguage()}
            options={metadataLanguageOptions(metadataLanguage())}
            error={serverError("metadataLanguage")}
            onChange={setMetadataLanguage}
          />
          <Show when={systems()}>
            {(s) => (
              <Select
                label={t("settings.ratingCountry")}
                hint={t("setup.ratingCountryHint")}
                value={ratingCountry()}
                options={s().map((r) => ({
                  value: r.country,
                  label: t("settings.ratingCountryOption", { country: countryName(r.country), system: r.name }),
                }))}
                error={serverError("ratingCountry")}
                onChange={setRatingCountry}
              />
            )}
          </Show>
        </fieldset>
        <ErrorText reserve>{otherError()}</ErrorText>
        <Button type="submit" variant="primary" class="btn-block" busy={action.pending()}>
          {t("setup.submit")}
        </Button>
      </form>
    </AuthFrame>
  );
}
