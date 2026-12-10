// Add or edit a profile: name, colour, age limit, only titles for children (when adding it follows
// the age limit, on at 9 or lower, until it is switched by hand), hide spoilers, default audio and
// subtitles, and PIN; an existing profile can also be deleted, after a question that lists what
// goes with it.
import { createResource, createSignal, createUniqueId, For, Show, type JSX } from "solid-js";
import type { ManagedProfile, RatingSystem, SubtitleMode } from "../api/types";
import { lang, t } from "../i18n";
import { useSession } from "../state/session";
import { Button } from "../ui/Button";
import { Dialog } from "../ui/Dialog";
import { ErrorText, failureText } from "../ui/ErrorText";
import { Field } from "../ui/Field";
import { profileColors } from "../ui/profileColors";
import { languageChoices, languageName } from "./languages";
import { SkeletonRows } from "../ui/Skeletons";

export interface ProfileDialogProps {
  /** The profile to edit; none adds a new one. */
  profile?: ManagedProfile;
  ages: number[];
  ratingSystem: RatingSystem;
  /** Something changed on the server: reload. */
  onChanged: () => void;
  onClose: () => void;
}

const PIN = /^\d{4}$/;

const subtitleModes: [SubtitleMode, string][] = [
  ["off", "hh.subtitlesOff"],
  ["always", "hh.subtitlesAlways"],
  ["foreign", "hh.subtitlesForeign"],
];

/**
 * "Up to PG-13 (13 years)", or "Up to 12 years" when the label is the age itself, as in the
 * admin screen. An age without a label of its own (set under another rating country) takes
 * the label of the nearest lower age.
 */
export function ageLabel(system: RatingSystem, age: number): string {
  const lower = system.levels.filter((l) => l.age <= age).map((l) => l.age);
  const at = lower.length ? Math.max(...lower) : undefined;
  const label = at === undefined ? "" : [...new Set(system.levels.filter((l) => l.age === at).map((l) => l.label))].join(" / ");
  return !label || label === String(age) ? t("hh.ageOption", { age }) : t("hh.ageOptionLevel", { label, age });
}

function countryName(code: string): string {
  try {
    return new Intl.DisplayNames([lang()], { type: "region" }).of(code.toUpperCase()) ?? code;
  } catch {
    return code;
  }
}

export function ProfileDialog(props: ProfileDialogProps): JSX.Element {
  const session = useSession();
  const profile = props.profile;
  const [name, setName] = createSignal(profile?.name ?? "");
  const [color, setColor] = createSignal(profile?.color ?? "amber");
  const [maxAge, setMaxAge] = createSignal(profile?.maxAge ?? null);
  const [hideSpoilers, setHideSpoilers] = createSignal(profile?.hideSpoilers ?? true);
  const spoilerHint = createUniqueId();
  const [kidsOnly, setKidsOnly] = createSignal(profile?.kidsOnly ?? false);
  const kidsHint = createUniqueId();
  // Adding: the switch follows the age limit until it is switched by hand.
  let kidsTouched = false;
  const kidsDefault = (age: number | null) => age !== null && age <= 9;
  const chooseMaxAge = (age: number | null) => {
    setMaxAge(age);
    if (!profile && !kidsTouched) setKidsOnly(kidsDefault(age));
  };
  const [audioLanguage, setAudioLanguage] = createSignal(profile?.audioLanguage ?? "");
  const [subtitleMode, setSubtitleMode] = createSignal<SubtitleMode>(profile?.subtitleMode ?? "off");
  // Kept while subtitles are off, so turning them on again offers the last language; sent as "" then.
  const [subtitleLanguage, setSubtitleLanguage] = createSignal(
    profile?.subtitleLanguage || (languageChoices.includes(lang()) ? lang() : "en"),
  );
  // The offered languages, plus the stored one when it is not among them (set in the admin screen).
  const languageOptions = (current: string) =>
    current !== "" && !languageChoices.includes(current) ? [...languageChoices, current] : languageChoices;
  const languages = () => ({
    audioLanguage: audioLanguage(),
    subtitleMode: subtitleMode(),
    subtitleLanguage: subtitleMode() === "off" ? "" : subtitleLanguage(),
  });
  const [pin, setPin] = createSignal("");
  const [removePin, setRemovePin] = createSignal(false);
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal<string | null>(null);
  const [deleting, setDeleting] = createSignal(false);
  // The system's limits, plus the stored one when it is not among them.
  const ages = () => {
    const current = maxAge();
    return current !== null && !props.ages.includes(current) ? [...props.ages, current].sort((a, b) => a - b) : props.ages;
  };

  async function save(e: SubmitEvent) {
    e.preventDefault();
    if (busy()) return;
    // Removing the PIN needs no valid new one; the field is ignored then.
    if (!removePin() && pin() !== "" && !PIN.test(pin())) {
      setError(t("hh.pinInvalid"));
      return;
    }
    setError(null);
    setBusy(true);
    try {
      if (profile) {
        await session.web.updateProfile(profile.id, {
          name: name().trim(),
          color: color(),
          maxAge: maxAge(),
          kidsOnly: kidsOnly(),
          hideSpoilers: hideSpoilers(),
          ...languages(),
        });
        if (removePin()) await session.web.clearPin(profile.id);
        else if (pin() !== "") await session.web.setPin(profile.id, pin());
      } else {
        await session.web.createProfile({
          name: name().trim(),
          color: color(),
          hideSpoilers: hideSpoilers(),
          ...languages(),
          ...(pin() !== "" ? { pin: pin() } : {}),
          ...(maxAge() !== null ? { maxAge: maxAge() } : {}),
          ...(kidsOnly() !== kidsDefault(maxAge()) ? { kidsOnly: kidsOnly() } : {}),
        });
      }
    } catch (err) {
      if (!session.handleAuthError(err)) setError(failureText(err));
      setBusy(false);
      props.onChanged();
      return;
    }
    props.onChanged();
    props.onClose();
  }

  return (
    <>
      <Dialog title={profile ? t("hh.profile.editTitle", { name: profile.name }) : t("hh.profile.addTitle")} onClose={props.onClose}>
        <form class="form hh-form" onSubmit={(e) => void save(e)}>
          <Field
            label={t("hh.name")}
            required
            maxLength={40}
            autocomplete="off"
            data-autofocus
            value={name()}
            onInput={(e) => setName(e.currentTarget.value)}
          />
          <fieldset class="hh-fieldset">
            <legend>{t("hh.color")}</legend>
            <div class="hh-colors">
              <For each={Object.keys(profileColors)}>
                {(key) => (
                  <label class="hh-color">
                    <input type="radio" name="color" value={key} checked={color() === key} onChange={() => setColor(key)} />
                    <span class={`avatar avatar-${key} hh-swatch`} aria-hidden="true" />
                    <span class="sr-only">{t(`hh.color.${key}`)}</span>
                  </label>
                )}
              </For>
            </div>
          </fieldset>
          <div class="field">
            <label for="hh-age">{t("hh.ageLimit")}</label>
            <select
              id="hh-age"
              class="input"
              aria-describedby="hh-age-hint"
              onChange={(e) => chooseMaxAge(e.currentTarget.value === "" ? null : Number(e.currentTarget.value))}
            >
              <option value="" selected={maxAge() === null}>
                {t("hh.noAgeLimit")}
              </option>
              <For each={ages()}>
                {(a) => (
                  <option value={String(a)} selected={maxAge() === a}>
                    {ageLabel(props.ratingSystem, a)}
                  </option>
                )}
              </For>
            </select>
            <span id="hh-age-hint" class="hh-hint">
              {t("hh.ageHint", { system: props.ratingSystem.name, country: countryName(props.ratingSystem.country) })}
            </span>
          </div>
          <div class="hh-switch">
            <label class="check">
              <input
                type="checkbox"
                role="switch"
                checked={kidsOnly()}
                aria-describedby={kidsHint}
                onChange={(e) => {
                  kidsTouched = true;
                  setKidsOnly(e.currentTarget.checked);
                }}
              />
              {t("hh.kidsOnly")}
            </label>
            <span id={kidsHint} class="hh-hint">
              {t("hh.kidsOnlyHint")}
            </span>
          </div>
          <div class="hh-switch">
            <label class="check">
              <input
                type="checkbox"
                role="switch"
                checked={hideSpoilers()}
                aria-describedby={spoilerHint}
                onChange={(e) => setHideSpoilers(e.currentTarget.checked)}
              />
              {t("hh.hideSpoilers")}
            </label>
            <span id={spoilerHint} class="hh-hint">
              {t("hh.hideSpoilersHint")}
            </span>
          </div>
          <div class="field">
            <label for="hh-audio">{t("hh.audioLanguage")}</label>
            <select id="hh-audio" class="input" onChange={(e) => setAudioLanguage(e.currentTarget.value)}>
              <option value="" selected={audioLanguage() === ""}>
                {t("hh.audioOriginal")}
              </option>
              <For each={languageOptions(audioLanguage())}>
                {(c) => (
                  <option value={c} selected={audioLanguage() === c}>
                    {languageName(c)}
                  </option>
                )}
              </For>
            </select>
          </div>
          <div class="field">
            <label for="hh-subtitles">{t("hh.subtitles")}</label>
            <select id="hh-subtitles" class="input" onChange={(e) => setSubtitleMode(e.currentTarget.value as SubtitleMode)}>
              <For each={subtitleModes}>
                {([m, key]) => (
                  <option value={m} selected={subtitleMode() === m}>
                    {t(key)}
                  </option>
                )}
              </For>
            </select>
          </div>
          <Show when={subtitleMode() !== "off"}>
            <div class="field">
              <label for="hh-subtitle-language">{t("hh.subtitleLanguage")}</label>
              <select id="hh-subtitle-language" class="input" onChange={(e) => setSubtitleLanguage(e.currentTarget.value)}>
                <For each={languageOptions(subtitleLanguage())}>
                  {(c) => (
                    <option value={c} selected={subtitleLanguage() === c}>
                      {languageName(c)}
                    </option>
                  )}
                </For>
              </select>
            </div>
          </Show>
          <Field
            label={profile?.hasPin ? t("hh.pinChange") : t("hh.pinField")}
            inputMode="numeric"
            maxLength={4}
            autocomplete="off"
            disabled={removePin()}
            value={pin()}
            onInput={(e) => setPin(e.currentTarget.value)}
          />
          <Show when={profile?.hasPin}>
            <label class="check">
              <input type="checkbox" checked={removePin()} onChange={(e) => setRemovePin(e.currentTarget.checked)} />
              {t("hh.pinRemove")}
            </label>
          </Show>
          <ErrorText message={error()} />
          <div class="dialog-actions hh-actions">
            <Show when={profile}>
              <Button variant="danger" class="hh-delete" onClick={() => setDeleting(true)}>
                {t("hh.delete")}
              </Button>
            </Show>
            <Button type="submit" disabled={busy()}>
              {t("hh.save")}
            </Button>
          </div>
        </form>
      </Dialog>
      <Show when={deleting() && profile}>
        {(p) => (
          <DeleteProfileDialog
            profile={p()}
            onDeleted={() => {
              props.onChanged();
              props.onClose();
            }}
            onClose={() => setDeleting(false)}
          />
        )}
      </Show>
    </>
  );
}

/** The question before deleting: lists the users and TVs that go with the profile, or why it cannot. */
function DeleteProfileDialog(props: { profile: ManagedProfile; onDeleted: () => void; onClose: () => void }): JSX.Element {
  const session = useSession();
  const [deps, { refetch }] = createResource(() =>
    session.web.profileDependents(props.profile.id).catch((e: unknown) => {
      session.handleAuthError(e);
      throw e;
    }),
  );
  const [busy, setBusy] = createSignal(false);
  const [error, setError] = createSignal<string | null>(null);

  async function confirm() {
    if (busy()) return;
    setBusy(true);
    setError(null);
    try {
      await session.web.deleteProfile(props.profile.id);
    } catch (e) {
      if (!session.handleAuthError(e)) setError(failureText(e));
      setBusy(false);
      return;
    }
    props.onDeleted();
    props.onClose();
  }

  return (
    <Dialog title={t("hh.deleteProfileTitle", { name: props.profile.name })} onClose={props.onClose}>
      <Show when={!deps.error} fallback={<ErrorText message={failureText(deps.error)} />}>
        <Show when={deps()} fallback={<SkeletonRows count={2} />}>
          {(d) => (
            <>
              <Show when={d().users.length > 0 || d().devices.length > 0} fallback={<p class="dialog-message">{t("hh.deleteProfileNothing")}</p>}>
                <p class="dialog-message">{t("hh.deleteProfileLead")}</p>
                <Show when={d().users.length > 0}>
                  <div class="hh-goes">
                    <h3>{t("hh.deleteProfileUsers")}</h3>
                    <ul>
                      <For each={d().users}>{(u) => <li>{u.username}</li>}</For>
                    </ul>
                  </div>
                </Show>
                <Show when={d().devices.length > 0}>
                  <div class="hh-goes">
                    <h3>{t("hh.deleteProfileTvs")}</h3>
                    <ul>
                      <For each={d().devices}>{(v) => <li>{v.name}</li>}</For>
                    </ul>
                  </div>
                </Show>
              </Show>
            </>
          )}
        </Show>
      </Show>
      <ErrorText message={error()} />
      <div class="dialog-actions">
        <Button variant="outline" data-autofocus onClick={props.onClose}>
          {t("common.cancel")}
        </Button>
        <Show when={deps.error}>
          <Button variant="outline" onClick={() => void refetch()}>
            {t("common.retry")}
          </Button>
        </Show>
        <Show when={deps.state === "ready"}>
          <Button variant="danger" disabled={busy()} onClick={() => void confirm()}>
            {t("hh.deleteProfileConfirm")}
          </Button>
        </Show>
      </div>
    </Dialog>
  );
}
