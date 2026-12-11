// First start, step 2: the languages. The admin screen's language applies at
// once (stored in the browser); the language of titles and descriptions and
// the rating country (prefilled from the browser) are saved with
// PUT /settings. Then on to the network step. Going back shows the saved
// choice; after the first start the guard leads away from this page.
import { useNavigate } from "@solidjs/router";
import { createSignal, onMount, Show } from "solid-js";
import { api } from "../api/client";
import type { Household, RatingSystem, Settings } from "../api/types";
import AuthFrame from "../components/AuthFrame";
import Button from "../components/Button";
import ErrorText from "../components/ErrorText";
import Select from "../components/Select";
import { createAction } from "../forms";
import { errorText, lang, setLang, t, type Lang } from "../i18n";
import { browserLanguages, metadataLanguageOptions, suggestMetadataLanguage, suggestRatingCountry, uiLanguages } from "../locale";
import { countryName } from "../ratings";

/** The PUT /settings body of this step. */
interface LanguageChanges {
  metadataLanguage: string;
  ratingCountry?: string;
}

// The choice saved by this step (this tab only), so going back shows it
// instead of the browser's suggestions.
const savedKey = "yomi.setupLanguages";

function savedChoice(): LanguageChanges | undefined {
  try {
    const v = JSON.parse(sessionStorage.getItem(savedKey) ?? "null") as LanguageChanges | null;
    return v && typeof v.metadataLanguage === "string" ? v : undefined;
  } catch {
    return undefined;
  }
}

function rememberChoice(c: LanguageChanges): void {
  try {
    sessionStorage.setItem(savedKey, JSON.stringify(c));
  } catch {
    // Not remembered; going back shows the suggestions again.
  }
}

// The default household's name per admin language, as the first start gives
// it (POST /setup, from the language of the account step).
const defaultHouseholdNames: Record<Lang, string> = { en: "Home", nl: "Thuis" };

/**
 * Renames the one household to the default name of `l` while it has the
 * other language's default name (a name of its own stays). Best effort.
 */
async function renameDefaultHousehold(l: Lang): Promise<void> {
  try {
    const hs = await api<Household[]>("GET", "/households");
    const want = defaultHouseholdNames[l];
    if (hs.length !== 1 || hs[0].name === want || !Object.values(defaultHouseholdNames).includes(hs[0].name)) return;
    await api("PUT", `/households/${hs[0].id}`, { name: want });
  } catch {
    // The name stays; it can be changed under Profiles.
  }
}

// Server errors shown at a field; others go below the form.
const fieldOf: Record<string, "metadataLanguage" | "ratingCountry"> = {
  invalid_metadata_language: "metadataLanguage",
  invalid_rating_country: "ratingCountry",
};

export default function SetupLanguages() {
  const navigate = useNavigate();
  const saved = savedChoice();
  const [metadataLanguage, setMetadataLanguage] = createSignal(saved?.metadataLanguage ?? suggestMetadataLanguage(browserLanguages()));
  // The rating countries (GET /rating-systems); without them the select is
  // left out and the server's country stays.
  const [systems, setSystems] = createSignal<RatingSystem[]>();
  const [ratingCountry, setRatingCountry] = createSignal("");
  onMount(() => {
    api<RatingSystem[]>("GET", "/rating-systems").then(
      (s) => {
        if (!Array.isArray(s) || s.length === 0) return;
        setSystems(s);
        const countries = s.map((x) => x.country);
        const c = saved?.ratingCountry;
        setRatingCountry(c && countries.includes(c) ? c : suggestRatingCountry(browserLanguages(), countries));
      },
      () => {},
    );
  });
  const save = createAction((c: LanguageChanges) => api<Settings>("PUT", "/settings", c));

  const serverError = (field: string) => {
    const e = save.error();
    return e && fieldOf[e.code] === field ? errorText(e) : undefined;
  };
  const otherError = () => {
    const e = save.error();
    return e && !fieldOf[e.code] ? errorText(e) : undefined;
  };

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    const country = systems() ? ratingCountry() : "";
    const c: LanguageChanges = { metadataLanguage: metadataLanguage(), ...(country ? { ratingCountry: country } : {}) };
    if (save.pending()) return;
    await save.run(c);
    if (save.error()) return;
    rememberChoice(c);
    await renameDefaultHousehold(lang());
    navigate("/setup/address");
  }

  return (
    <AuthFrame step={2} wide title={t("setupLanguages.title")} intro={t("setupLanguages.intro")}>
      <form class="form auth-form" onSubmit={(e) => void submit(e)} novalidate>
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
        <ErrorText reserve>{otherError()}</ErrorText>
        <Button type="submit" variant="primary" class="btn-block" busy={save.pending()}>
          {t("setupLanguages.submit")}
        </Button>
      </form>
    </AuthFrame>
  );
}
