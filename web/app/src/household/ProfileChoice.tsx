// "Whole household" or "One profile" as two cards: how a user or an invitation is
// tied to the household. The chosen card has a yellow border; the profile is
// picked with a select inside the "One profile" card (choosing a profile there
// also chooses that card). Shared by UserDialog and InviteDialog.
import { createUniqueId, For, Show, type JSX } from "solid-js";
import type { ManagedProfile } from "../api/types";
import { t } from "../i18n";

export interface ProfileChoiceProps {
  householdName: string;
  profiles: ManagedProfile[];
  /** The chosen profile id; null is the whole household. */
  value: number | null;
  /** True while "One profile" is chosen (even before a profile is). */
  single: boolean;
  onMode(single: boolean): void;
  onProfile(id: number): void;
  hints?: boolean;
  legend: string;
}

export function ProfileChoice(props: ProfileChoiceProps): JSX.Element {
  const group = createUniqueId();

  function chooseSingle() {
    props.onMode(true);
    // A card with a select always has a profile: the first, until another is picked.
    if (props.value === null && props.profiles.length > 0) props.onProfile(props.profiles[0].id);
  }

  return (
    <fieldset class="hh-fieldset">
      <legend>{props.legend}</legend>
      <label class="hh-card" classList={{ selected: !props.single }}>
        <input type="radio" name={`${group}-mode`} checked={!props.single} onChange={() => props.onMode(false)} />
        <span class="hh-option-text">
          <span class="hh-card-title">{t("hh.wholeHousehold", { name: props.householdName })}</span>
          <Show when={props.hints}>
            <span class="hh-hint">{t("hh.invite.wholeHint")}</span>
          </Show>
        </span>
      </label>
      <div class="hh-card hh-card-profile" classList={{ selected: props.single }}>
        <label class="hh-card-main">
          <input type="radio" name={`${group}-mode`} checked={props.single} onChange={chooseSingle} />
          <span class="hh-option-text">
            <span class="hh-card-title">{t("hh.oneProfile")}</span>
            <Show when={props.hints}>
              <span class="hh-hint">{t("hh.invite.oneHint")}</span>
            </Show>
          </span>
        </label>
        <select
          class="input hh-card-select"
          aria-label={t("hh.profileChoice")}
          disabled={props.profiles.length === 0}
          onChange={(e) => {
            props.onMode(true);
            props.onProfile(Number(e.currentTarget.value));
          }}
        >
          <Show when={props.value === null}>
            <option value="" disabled selected>
              {t("hh.profileChoice")}
            </option>
          </Show>
          <For each={props.profiles}>
            {(p) => (
              <option value={String(p.id)} selected={props.value === p.id}>
                {p.name}
              </option>
            )}
          </For>
        </select>
      </div>
    </fieldset>
  );
}
