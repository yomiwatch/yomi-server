// First start, step 2: the languages. The admin screen's language applies at
// once (stored in the browser); the language of titles and descriptions and
// the rating country (prefilled from the browser) are saved with
// PUT /settings. Then on to the network step.
import { useNavigate } from "@solidjs/router";
import { createSignal, onMount, Show } from "solid-js";
import { api } from "../api/client";
import type { RatingSystem, Settings } from "../api/types";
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

// Server errors shown at a field; others go below the form.
const fieldOf: Record<string, "metadataLanguage" | "ratingCountry"> = {
  invalid_metadata_language: "metadataLanguage",
  invalid_rating_country: "ratingCountry",
};

export default function SetupLanguages() {
  const navigate = useNavigate();
  const [metadataLanguage, setMetadataLanguage] = createSignal(suggestMetadataLanguage(browserLanguages()));
  // The rating countries (GET /rating-systems); without them the select is
  // left out and the server's country stays.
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
    await save.run({ metadataLanguage: metadataLanguage(), ...(country ? { ratingCountry: country } : {}) });
    if (save.error()) return;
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
