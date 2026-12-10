// Settings → General: server name, the language of titles and
// descriptions, the rating country, the update check, the announcement
// on the local network and the password confirmation before changes. At the top, outside Save, the admin screen's
// language (per browser, applies at once).
import { createSignal, createUniqueId, onMount, Show } from "solid-js";
import { api } from "../../api/client";
import type { Internet } from "../../api/types";
import { setServerName } from "../../auth";
import Button from "../../components/Button";
import Field from "../../components/Field";
import Select from "../../components/Select";
import Switch from "../../components/Switch";
import { lang, setLang, t, type Lang } from "../../i18n";
import { metadataLanguageOptions, uiLanguages } from "../../locale";
import { countryName, useRatingSystems } from "../../ratings";
import { createSettingsForm } from "../../settingsForm";
import SettingsPage, { createPageFocus, createSaveErrors } from "./SettingsPage";

/** The PUT /settings body of this page: only the fields that changed. */
interface GeneralChanges {
  serverName?: string;
  metadataLanguage?: string;
  ratingCountry?: string;
  updateCheck?: boolean;
  announceLan?: boolean;
  adminConfirmPassword?: boolean;
}

// Errors of Save shown at their field; the rest in the save bar.
const fieldOf: Record<string, string> = {
  invalid_server_name: "serverName",
  invalid_metadata_language: "metadataLanguage",
};

export default function General() {
  const [serverName, setServerNameInput] = createSignal("");
  const [metadataLanguage, setMetadataLanguage] = createSignal("");
  const [ratingCountry, setRatingCountry] = createSignal("");
  // The rating countries offered (shared with the rating labels, ratings.ts);
  // without them the current one stays.
  const ratings = useRatingSystems();
  const [updateCheck, setUpdateCheck] = createSignal(true);
  const [announceLan, setAnnounceLan] = createSignal(true);
  const [adminConfirm, setAdminConfirm] = createSignal(false);
  // On a VPS (GET /internet) the server never announces, so the switch would do nothing.
  const [vps, setVps] = createSignal(false);
  onMount(() => {
    // Best effort: without an answer the switch stays.
    api<Internet>("GET", "/internet")
      .then((i) => setVps(i.vps === true))
      .catch(() => {});
  });

  const updateCheckId = createUniqueId();
  const announceLanId = createUniqueId();
  const adminConfirmId = createUniqueId();
  const focus = createPageFocus();

  const form = createSettingsForm<GeneralChanges>({
    fill(s) {
      setServerNameInput(s.serverName);
      setMetadataLanguage(s.metadataLanguage);
      setRatingCountry(s.ratingCountry ?? "");
      setUpdateCheck(s.updateCheck !== false);
      setAnnounceLan(s.announceLan !== false);
      setAdminConfirm(s.adminConfirmPassword === true);
    },
    changes(s) {
      const c: GeneralChanges = {};
      if (serverName() !== s.serverName) c.serverName = serverName();
      if (metadataLanguage() !== s.metadataLanguage) c.metadataLanguage = metadataLanguage();
      if (ratingCountry() !== (s.ratingCountry ?? "")) c.ratingCountry = ratingCountry();
      if (updateCheck() !== (s.updateCheck !== false)) c.updateCheck = updateCheck();
      if (announceLan() !== (s.announceLan !== false)) c.announceLan = announceLan();
      if (adminConfirm() !== (s.adminConfirmPassword === true)) c.adminConfirmPassword = adminConfirm();
      return c;
    },
    onSaved(s, c) {
      if (c.serverName !== undefined) setServerName(s.serverName);
    },
    onError: () => {
      if (errors.atField()) focus.firstInvalid();
    },
    focusAfterDiscard: focus.afterDiscard,
  });
  const errors = createSaveErrors(form, fieldOf, () => false);

  const ratingOptions = () => {
    const opts = (ratings.systems() ?? []).map((r) => ({
      value: r.country,
      label: t("settings.ratingCountryOption", { country: countryName(r.country), system: r.name }),
    }));
    const cur = ratingCountry();
    if (cur && !opts.some((o) => o.value === cur)) opts.push({ value: cur, label: countryName(cur) });
    return opts;
  };

  const languageOptions = () => metadataLanguageOptions(metadataLanguage());

  return (
    <SettingsPage section="general" form={form} focus={focus} barError={errors.bar()}>
      {() => (
        <section class="card" aria-labelledby="settings-page-title">
          <Field
            label={t("settings.serverName")}
            hint={t("settings.serverNameHint")}
            value={serverName()}
            maxLength={64}
            error={errors.field("serverName")}
            onInput={(e) => setServerNameInput(e.currentTarget.value)}
          />
          {/* Not a server setting: applies at once, in this browser (outside Save and the save bar). */}
          <Select
            label={t("language.label")}
            hint={t("language.hint")}
            value={lang()}
            options={uiLanguages.map((l) => ({ value: l.value, label: t(l.key), lang: l.value }))}
            onChange={(v) => setLang(v as Lang)}
          />
          <Select
            label={t("settings.metadataLanguage")}
            hint={t("settings.metadataLanguageHint")}
            value={metadataLanguage()}
            options={languageOptions()}
            error={errors.field("metadataLanguage")}
            onChange={setMetadataLanguage}
          />
          <Show when={ratingOptions().length > 0}>
            <Select
              label={t("settings.ratingCountry")}
              hint={t("settings.ratingCountryHint")}
              value={ratingCountry()}
              options={ratingOptions()}
              onChange={setRatingCountry}
            />
          </Show>
          <div class="settings-row">
            <Switch
              id={updateCheckId}
              labelledBy={`${updateCheckId}-text`}
              describedBy={`${updateCheckId}-hint`}
              checked={updateCheck()}
              onChange={setUpdateCheck}
            />
            <span id={`${updateCheckId}-text`}>{t("settings.updateCheck")}</span>
          </div>
          <p class="settings-note" id={`${updateCheckId}-hint`}>
            {t("settings.updateCheckHint")}
          </p>
          <Show when={!vps()}>
            <div class="settings-row">
              <Switch
                id={announceLanId}
                labelledBy={`${announceLanId}-text`}
                describedBy={`${announceLanId}-hint`}
                checked={announceLan()}
                onChange={setAnnounceLan}
              />
              <span id={`${announceLanId}-text`}>{t("settings.announceLan")}</span>
            </div>
            <p class="settings-note" id={`${announceLanId}-hint`}>
              {t("settings.announceLanHint")}
            </p>
          </Show>
          <div class="settings-row">
            <Switch
              id={adminConfirmId}
              labelledBy={`${adminConfirmId}-text`}
              describedBy={`${adminConfirmId}-hint`}
              checked={adminConfirm()}
              onChange={setAdminConfirm}
            />
            <span id={`${adminConfirmId}-text`}>{t("settings.adminConfirm")}</span>
          </div>
          <p class="settings-note" id={`${adminConfirmId}-hint`}>
            {t("settings.adminConfirmHint")}
          </p>
          <Show when={ratings.failed()}>
            <div class="form-actions">
              <span class="field-hint">{t("settings.ratingSystemsFailed")}</span>
              <Button size="sm" onClick={() => void ratings.reload()}>
                {t("common.retry")}
              </Button>
            </div>
          </Show>
        </section>
      )}
    </SettingsPage>
  );
}
