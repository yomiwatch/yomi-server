// "Whole household" or "One profile" with profile chips: how a user or an
// invitation is tied to the household. Shared by UserDialog and InviteDialog.
import { createUniqueId, For, Show, type JSX } from "solid-js";
import type { ManagedProfile } from "../api/types";
import { t } from "../i18n";
import { Avatar } from "../ui/Avatar";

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
  return (
    <fieldset class="hh-fieldset">
      <legend>{props.legend}</legend>
      <label class="hh-option">
        <input type="radio" name={`${group}-mode`} checked={!props.single} onChange={() => props.onMode(false)} />
        <span class="hh-option-text">
          <span>{t("hh.wholeHousehold", { name: props.householdName })}</span>
          <Show when={props.hints}>
            <span class="hh-hint">{t("hh.invite.wholeHint")}</span>
          </Show>
        </span>
      </label>
      <label class="hh-option">
        <input type="radio" name={`${group}-mode`} checked={props.single} onChange={() => props.onMode(true)} />
        <span class="hh-option-text">
          <span>{t("hh.oneProfile")}</span>
          <Show when={props.hints}>
            <span class="hh-hint">{t("hh.invite.oneHint")}</span>
          </Show>
        </span>
      </label>
      <Show when={props.single}>
        <div class="hh-chips" role="radiogroup" aria-label={t("hh.profileChoice")}>
          <For each={props.profiles}>
            {(p) => (
              <label class="hh-chip" classList={{ selected: props.value === p.id }}>
                <input type="radio" name={`${group}-profile`} checked={props.value === p.id} onChange={() => props.onProfile(p.id)} />
                <Avatar name={p.name} color={p.color} size="s" />
                <span>{p.name}</span>
              </label>
            )}
          </For>
        </div>
      </Show>
    </fieldset>
  );
}
