// "Add profile" / "Edit profile": name, household (only with several), age
// limit (with the rating country's labels once loaded, see ratings.ts),
// "only titles for children" (when adding it follows the age limit, on at 9
// or lower, until it is switched by hand), colour, "hide spoilers" (on by
// default; sent only when it is off or changed) and PIN.
// Adding: with the PIN switch on, the PIN is typed here and sent along in
// POST /profiles {…, pin}.
// Editing: Save sends PUT /profiles/{id} with only the changed fields
// (maxAge null = no limit). The PIN is changed at once, outside Save:
// switching it on or "Change PIN" opens PinDialog, switching it off asks
// first and then sends DELETE /profiles/{id}/pin. "Delete" asks first, and
// names the users tied to the profile and the TVs locked to it, which are
// deleted with it (GET /profiles/{id}/dependents); when those can't be
// read the confirmation does not open and the error shows in the dialog.
// Closing it with input that Save would still send asks first.
// Mount it while it should be open (it reads `existing` once).
import { createSignal, createUniqueId, For, Show } from "solid-js";
import { api } from "../api/client";
import type { Household, MaxAge, Profile, ProfileDependents, SubtitleMode } from "../api/types";
import { colorHex, firstFreeColor, profileColors, type ColorKey } from "../colors";
import Button from "../components/Button";
import ConfirmDialog from "../components/ConfirmDialog";
import Dialog from "../components/Dialog";
import { createDiscardGuard } from "../components/DiscardGuard";
import ErrorText from "../components/ErrorText";
import Field from "../components/Field";
import Select from "../components/Select";
import Switch from "../components/Switch";
import { createAction } from "../forms";
import { errorText, t } from "../i18n";
import { countryName, currentRatingSystem, limitAges, ratingLabel } from "../ratings";
import { languageName, subtitleLanguageChoices } from "../pages/settings/Subtitles";
import PinDialog, { checkPin, PinFields } from "./PinDialog";

/** The age limits offered while the rating system is unknown. */
const fallbackAges: MaxAge[] = [6, 9, 12, 14, 16];

/** "Up to PG-13 (13 years)", or "Up to 12 years" when the label is the age itself. */
function limitLabel(age: number): string {
  const l = ratingLabel(currentRatingSystem(), age);
  return !l || l.label === String(age) ? t("profileDialog.maxAge.age", { age }) : t("profileDialog.maxAge.level", { label: l.label, age });
}

export interface ColorPickerProps {
  value: ColorKey;
  onChange(key: ColorKey): void;
  labelledBy: string;
}

/**
 * The 8 colour swatches as a radio group: one tab stop (the chosen swatch),
 * arrow keys move and choose, Home / End the first / last.
 */
export function ColorPicker(props: ColorPickerProps) {
  const buttons: HTMLButtonElement[] = [];

  function onKeyDown(e: KeyboardEvent, i: number) {
    const n = profileColors.length;
    let next: number;
    switch (e.key) {
      case "ArrowRight":
      case "ArrowDown":
        next = (i + 1) % n;
        break;
      case "ArrowLeft":
      case "ArrowUp":
        next = (i - 1 + n) % n;
        break;
      case "Home":
        next = 0;
        break;
      case "End":
        next = n - 1;
        break;
      default:
        return;
    }
    e.preventDefault();
    props.onChange(profileColors[next].key);
    buttons[next]?.focus();
  }

  return (
    <div class="color-picker" role="radiogroup" aria-labelledby={props.labelledBy}>
      <For each={profileColors}>
        {(c, i) => (
          <button
            ref={(el) => (buttons[i()] = el)}
            type="button"
            role="radio"
            class="color-swatch"
            style={{ "background-color": c.hex }}
            aria-checked={props.value === c.key ? "true" : "false"}
            aria-label={t(`colors.${c.key}`)}
            tabindex={props.value === c.key ? 0 : -1}
            onClick={() => props.onChange(c.key)}
            onKeyDown={(e) => onKeyDown(e, i())}
          />
        )}
      </For>
    </div>
  );
}

/** The first letter of a name, for the avatar. */
export function initial(name: string): string {
  return (Array.from(name.trim())[0] ?? "?").toUpperCase();
}

/** A round avatar in the profile's colour with its first letter. */
export function ProfileAvatar(props: { profile: Pick<Profile, "name" | "color"> }) {
  return (
    <span class="profile-avatar" style={{ "background-color": colorHex(props.profile.color) }} aria-hidden="true">
      {initial(props.profile.name)}
    </span>
  );
}

export interface ProfileDialogProps {
  /** The profile to change; without it a new one is added. */
  existing?: Profile;
  households: Household[];
  /** All profiles (a new profile gets the first colour none of them has). */
  profiles: Profile[];
  onClose(): void;
  /** Something was saved (also a PIN change while the dialog stays open). */
  onChanged(): void;
}

type Draft = { name: string; householdId: number; maxAge: MaxAge | null; color: ColorKey;
  kidsOnly: boolean;
  hideSpoilers: boolean;
  audioLanguage: string;
  subtitleMode: SubtitleMode;
  subtitleLanguage: string;
};

export default function ProfileDialog(props: ProfileDialogProps) {
  const existing = props.existing;
  const start: Draft = existing
    ? { name: existing.name, householdId: existing.householdId, maxAge: existing.maxAge, color: existing.color, kidsOnly: existing.kidsOnly, hideSpoilers: existing.hideSpoilers,
        audioLanguage: existing.audioLanguage,
        subtitleMode: existing.subtitleMode,
        subtitleLanguage: existing.subtitleLanguage,
      }
    : {
        name: "",
        householdId: props.households[0]?.id ?? 0,
        maxAge: null,
        color: firstFreeColor(props.profiles.map((p) => p.color)),
        kidsOnly: false,
        hideSpoilers: true,
        audioLanguage: "",
        subtitleMode: "off",
        subtitleLanguage: "",
      };

  const [name, setName] = createSignal(start.name);
  const [householdId, setHouseholdId] = createSignal(start.householdId);
  const [maxAge, setMaxAge] = createSignal<MaxAge | null>(start.maxAge);
  const [color, setColor] = createSignal<ColorKey>(start.color);
  const [hideSpoilers, setHideSpoilers] = createSignal(start.hideSpoilers);
  const [kidsOnly, setKidsOnly] = createSignal(start.kidsOnly);
  // Adding: the switch follows the age limit until it is switched by hand.
  let kidsTouched = false;
  const chooseMaxAge = (age: MaxAge | null) => {
    setMaxAge(age);
    if (!existing && !kidsTouched) setKidsOnly(age !== null && age <= 9);
  };
  const chooseKidsOnly = (on: boolean) => {
    kidsTouched = true;
    setKidsOnly(on);
  };
  const [audioLanguage, setAudioLanguage] = createSignal(start.audioLanguage);
  const [subtitleMode, setSubtitleMode] = createSignal<SubtitleMode>(start.subtitleMode);
  const [subtitleLanguage, setSubtitleLanguage] = createSignal(start.subtitleLanguage);
  const [nameError, setNameError] = createSignal<string>();

  // Adding: the PIN switch and the two fields.
  const [pinOn, setPinOn] = createSignal(false);
  const [pin, setPin] = createSignal("");
  const [repeat, setRepeat] = createSignal("");
  const [pinErrors, setPinErrors] = createSignal<{ pin?: string; repeat?: string }>();

  // Editing: whether the server has a PIN, and the PIN dialogs.
  const [hasPin, setHasPin] = createSignal(existing?.hasPin ?? false);
  const [pinDialog, setPinDialog] = createSignal<"set" | "change">();
  const [confirmRemovePin, setConfirmRemovePin] = createSignal(false);
  const [confirmDelete, setConfirmDelete] = createSignal(false);

  const formId = createUniqueId();
  const colorLabelId = createUniqueId();
  const pinLabelId = createUniqueId();
  const pinHintId = createUniqueId();
  const spoilersLabelId = createUniqueId();
  const spoilersHintId = createUniqueId();
  const kidsLabelId = createUniqueId();
  const kidsHintId = createUniqueId();

  const chooseHousehold = () => props.households.length > 1;

  const save = createAction(async (body: Record<string, unknown>) => {
    if (existing) await api("PUT", `/profiles/${existing.id}`, body);
    else await api("POST", "/profiles", body);
    return true;
  });

  const removePin = createAction(() => api("DELETE", `/profiles/${existing!.id}/pin`).then(() => true));
  const remove = createAction(() => api("DELETE", `/profiles/${existing!.id}`).then(() => true));
  // What the delete takes along. Without it the confirmation can't say
  // what goes, so it doesn't open (the error shows in the dialog).
  const [dependents, setDependents] = createSignal<ProfileDependents>();
  const loadDependents = createAction(() => api<ProfileDependents>("GET", `/profiles/${existing!.id}/dependents`));
  async function askDelete() {
    const d = await loadDependents.run();
    if (!d) return;
    setDependents(d);
    setConfirmDelete(true);
  }
  /** "Delete {name}…" and, when there are any, who is deleted with it. */
  const deleteMessage = () => {
    const d = dependents();
    const join = (names: string[]) => names.join(t("common.listSeparator"));
    return [
      t("profileDialog.deleteMessage", { name: existing?.name ?? "" }),
      d && d.users.length > 0 ? t("profileDialog.deleteUsers", { names: join(d.users.map((u) => u.username)) }) : "",
      d && d.devices.length > 0 ? t("profileDialog.deleteDevices", { names: join(d.devices.map((x) => x.name)) }) : "",
    ]
      .filter(Boolean)
      .join(" ");
  };

  /** The body of POST /profiles, or of PUT with only the changed fields. */
  function body(): Record<string, unknown> {
    const b: Record<string, unknown> = {};
    const n = name().trim();
    if (!existing) {
      b.name = n;
      b.color = color();
      if (chooseHousehold()) b.householdId = householdId();
      if (maxAge() !== null) b.maxAge = maxAge();
      // The server's default: on with an age limit of 9 or lower.
      const age = maxAge();
      if (kidsOnly() !== (age !== null && age <= 9)) b.kidsOnly = kidsOnly();
      if (!hideSpoilers()) b.hideSpoilers = false;
      if (audioLanguage() !== "") b.audioLanguage = audioLanguage();
      if (subtitleMode() !== "off") {
        b.subtitleMode = subtitleMode();
        b.subtitleLanguage = subtitleLanguage();
      }
      if (pinOn()) b.pin = pin();
      return b;
    }
    if (n !== existing.name) b.name = n;
    if (color() !== existing.color) b.color = color();
    if (householdId() !== existing.householdId) b.householdId = householdId();
    if (maxAge() !== existing.maxAge) b.maxAge = maxAge();
    if (kidsOnly() !== existing.kidsOnly) b.kidsOnly = kidsOnly();
    if (hideSpoilers() !== existing.hideSpoilers) b.hideSpoilers = hideSpoilers();
    if (audioLanguage() !== existing.audioLanguage) b.audioLanguage = audioLanguage();
    if (subtitleMode() !== existing.subtitleMode || subtitleLanguage() !== existing.subtitleLanguage) {
      b.subtitleMode = subtitleMode();
      b.subtitleLanguage = subtitleLanguage();
    }
    return b;
  }

  /** Input that Save would still send (PIN changes of a profile are saved at once). */
  const dirty = () => {
    if (existing) return Object.keys(body()).length > 0;
    return (
      name().trim() !== "" ||
      householdId() !== start.householdId ||
      maxAge() !== start.maxAge ||
      kidsOnly() !== start.kidsOnly ||
      color() !== start.color ||
      hideSpoilers() !== start.hideSpoilers ||
      audioLanguage() !== start.audioLanguage ||
      subtitleMode() !== start.subtitleMode ||
      subtitleLanguage() !== start.subtitleLanguage ||
      pinOn()
    );
  };
  const guard = createDiscardGuard(dirty, () => props.onClose());

  async function submit(e?: Event) {
    e?.preventDefault();
    const nameProblem = name().trim() === "" ? t("errors.profile_name_required") : undefined;
    setNameError(nameProblem);
    const pinProblem = !existing && pinOn() ? checkPin(pin(), repeat()) : undefined;
    setPinErrors(pinProblem);
    if (nameProblem || pinProblem) return;

    const b = body();
    if (existing && Object.keys(b).length === 0) {
      props.onClose();
      return;
    }
    if (await save.run(b)) {
      props.onChanged();
      props.onClose();
    }
  }

  function togglePin(on: boolean) {
    if (!existing) {
      setPinOn(on);
      if (!on) setPinErrors(undefined);
      return;
    }
    if (on) setPinDialog("set");
    else setConfirmRemovePin(true);
  }

  /** The stored language stays choosable when it is not among the offered ones. */
  const languageOptions = (current: string) => {
    const codes = current !== "" && !subtitleLanguageChoices.includes(current) ? [...subtitleLanguageChoices, current] : subtitleLanguageChoices;
    return codes.map((c) => ({ value: c, label: languageName(c) }));
  };
  const audioOptions = () => [{ value: "", label: t("profileDialog.audioOriginal") }, ...languageOptions(audioLanguage())];
  const modeOptions = () => [
    { value: "off", label: t("profileDialog.subtitlesOff") },
    { value: "always", label: t("profileDialog.subtitlesAlways") },
    { value: "foreign", label: t("profileDialog.subtitlesForeign") },
  ];
  function chooseMode(v: string) {
    const m = v as SubtitleMode;
    setSubtitleMode(m);
    if (m === "off") setSubtitleLanguage("");
    else if (subtitleLanguage() === "") setSubtitleLanguage(subtitleLanguageChoices[0]);
  }

  const householdOptions = () => props.households.map((h) => ({ value: String(h.id), label: h.name }));
  // The system's limits, plus the stored one when it has no label of its own
  // (set under another rating country).
  const ageOptions = () => {
    const system = currentRatingSystem();
    const ages = system ? limitAges(system) : fallbackAges;
    const current = maxAge();
    const all = current !== null && !ages.includes(current) ? [...ages, current].sort((a, b) => a - b) : ages;
    return [{ value: "", label: t("profileDialog.maxAge.none") }, ...all.map((a) => ({ value: String(a), label: limitLabel(a) }))];
  };
  const ageHint = () => {
    const system = currentRatingSystem();
    return system
      ? t("profileDialog.maxAgeHintSystem", { system: system.name, country: countryName(system.country) })
      : t("profileDialog.maxAgeHint");
  };

  return (
    <>
      <Dialog
        open
        title={existing ? t("profileDialog.editTitle") : t("profiles.add")}
        onClose={guard.close}
        footer={
          <>
            <Show when={existing}>
              <Button variant="danger" busy={loadDependents.pending()} onClick={() => void askDelete()}>
                {t("common.delete")}
              </Button>
              <span class="spacer" />
            </Show>
            <Button variant="secondary" onClick={guard.close}>
              {t("common.cancel")}
            </Button>
            <Button variant="primary" type="submit" form={formId} busy={save.pending()}>
              {existing ? t("common.save") : t("profiles.add")}
            </Button>
          </>
        }
      >
        <form id={formId} class="form" onSubmit={(e) => void submit(e)} novalidate>
          <Field
            data-autofocus
            label={t("profileDialog.name")}
            value={name()}
            maxlength={64}
            autocomplete="off"
            error={nameError()}
            onInput={(e) => setName(e.currentTarget.value)}
          />
          <Show when={chooseHousehold()}>
            <Select
              label={t("profileDialog.household")}
              options={householdOptions()}
              value={String(householdId())}
              onChange={(v) => setHouseholdId(Number(v))}
              hint={t("profileDialog.householdHint")}
            />
          </Show>
          <Select
            label={t("profileDialog.maxAge")}
            options={ageOptions()}
            value={maxAge() === null ? "" : String(maxAge())}
            onChange={(v) => chooseMaxAge(v === "" ? null : (Number(v) as MaxAge))}
            hint={ageHint()}
          />
          <div class="switch-row">
            <div class="switch-row-text">
              <span class="text-strong switch-row-title" id={kidsLabelId}>
                {t("profileDialog.kidsOnly")}
              </span>
              <span class="field-hint" id={kidsHintId}>
                {t("profileDialog.kidsOnlyHint")}
              </span>
            </div>
            <Switch checked={kidsOnly()} onChange={chooseKidsOnly} labelledBy={kidsLabelId} describedBy={kidsHintId} />
          </div>
          <div class="field">
            <span class="field-label" id={colorLabelId}>
              {t("profileDialog.color")}
            </span>
            <ColorPicker value={color()} onChange={setColor} labelledBy={colorLabelId} />
          </div>
          <div class="switch-row">
            <div class="switch-row-text">
              <span class="text-strong switch-row-title" id={spoilersLabelId}>
                {t("profileDialog.hideSpoilers")}
              </span>
              <span class="field-hint" id={spoilersHintId}>
                {t("profileDialog.hideSpoilersHint")}
              </span>
            </div>
            <Switch
              checked={hideSpoilers()}
              onChange={setHideSpoilers}
              labelledBy={spoilersLabelId}
              describedBy={spoilersHintId}
            />
          </div>
          <Select
            label={t("profileDialog.audioLanguage")}
            options={audioOptions()}
            value={audioLanguage()}
            onChange={setAudioLanguage}
          />
          <Select label={t("profileDialog.subtitles")} options={modeOptions()} value={subtitleMode()} onChange={chooseMode} />
          <Show when={subtitleMode() !== "off"}>
            <Select
              label={t("profileDialog.subtitleLanguage")}
              options={languageOptions(subtitleLanguage())}
              value={subtitleLanguage()}
              onChange={setSubtitleLanguage}
            />
          </Show>
          <div class="switch-row">
            <div class="switch-row-text">
              <span class="text-strong switch-row-title" id={pinLabelId}>
                {t("profileDialog.pin")}
              </span>
              <span class="field-hint" id={pinHintId}>
                {t("profileDialog.pinHint")}
              </span>
            </div>
            <Switch
              checked={existing ? hasPin() : pinOn()}
              onChange={togglePin}
              labelledBy={pinLabelId}
              describedBy={pinHintId}
            />
          </div>
          <Show when={!existing && pinOn()}>
            <PinFields pin={pin()} repeat={repeat()} onPin={setPin} onRepeat={setRepeat} errors={pinErrors()} />
          </Show>
          <Show when={existing && hasPin()}>
            <div class="pin-set">
              <span class="pin-set-text">{t("profileDialog.pinSet")}</span>
              <Button size="sm" onClick={() => setPinDialog("change")}>
                {t("profileDialog.changePin")}
              </Button>
            </div>
          </Show>
          <ErrorText>{save.error() ? errorText(save.error()!) : loadDependents.error() ? errorText(loadDependents.error()!) : undefined}</ErrorText>
        </form>
      </Dialog>

      <Show when={existing && pinDialog()}>
        {(mode) => (
          <PinDialog
            profile={existing!}
            change={mode() === "change"}
            onClose={() => setPinDialog(undefined)}
            onSaved={() => {
              setHasPin(true);
              setPinDialog(undefined);
              props.onChanged();
            }}
          />
        )}
      </Show>

      <ConfirmDialog
        open={confirmRemovePin()}
        title={t("profileDialog.removePinTitle")}
        message={t("profileDialog.removePinMessage", { name: existing?.name ?? "" })}
        confirmLabel={t("profileDialog.removePin")}
        danger
        busy={removePin.pending()}
        error={removePin.error() ? errorText(removePin.error()!) : undefined}
        onClose={() => {
          setConfirmRemovePin(false);
          removePin.reset();
        }}
        onConfirm={() => {
          void removePin.run().then((ok) => {
            if (!ok) return;
            setHasPin(false);
            setConfirmRemovePin(false);
            props.onChanged();
          });
        }}
      />

      <ConfirmDialog
        open={confirmDelete()}
        title={t("profileDialog.deleteTitle")}
        message={deleteMessage()}
        confirmLabel={t("common.delete")}
        danger
        busy={remove.pending()}
        error={remove.error() ? errorText(remove.error()!) : undefined}
        onClose={() => {
          setConfirmDelete(false);
          remove.reset();
        }}
        onConfirm={() => {
          void remove.run().then((ok) => {
            if (!ok) return;
            setConfirmDelete(false);
            props.onChanged();
            props.onClose();
          });
        }}
      />
      {guard.confirm}
    </>
  );
}
