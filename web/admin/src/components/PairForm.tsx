// Pairs a TV by the code it shows: the six-box code, a household select
// (only when there is more than one household, and then required), with
// chooseProfile a profile lock ("All profiles" or one profile of the chosen
// household; shown once the household is known and has profiles) and
// "Pair" → POST /devices/claim {code, householdId?, lockedProfileId?}.
//
// The claim only approves the code; the TV appears as a device once it has
// fetched its token (usually within seconds). So after the claim the form
// watches GET /devices for a device that was not there before, and then
// shows "Paired: <name>" and calls onPaired. Used on the first-start TV step
// and on Devices.
//
// Assumption: the first device that was not in the list before the claim is
// the TV that used this code. POST /devices/claim does not return the device,
// so a second TV pairing at the same moment (another admin, another code)
// could be taken for this one; at worst the wrong name is shown.
import { createSignal, createUniqueId, onCleanup, onMount, Show } from "solid-js";
import { api } from "../api/client";
import type { Device, Household, Profile } from "../api/types";
import { createAction } from "../forms";
import { cachedQuery, fetchQuery } from "../queries";
import { errorText, t } from "../i18n";
import Button from "./Button";
import CodeInput, { codeLength } from "./CodeInput";
import ErrorText from "./ErrorText";
import Icon from "./Icon";
import Select from "./Select";
import Spinner from "./Spinner";

export interface PairFormProps {
  onPaired(device: Device): void;
  /** Offer to lock the TV to one profile of its household. */
  chooseProfile?: boolean;
}

/** How often GET /devices is checked while waiting for the TV. */
export const pairPollMs = 2_000;
/** How long to wait for the TV: a code is valid for 10 minutes. */
export const pairWaitMs = 10 * 60_000;

type Waiting = "no" | "yes" | "timedOut";

export default function PairForm(props: PairFormProps) {
  const [code, setCode] = createSignal("");
  const [households, setHouseholds] = createSignal<Household[]>(cachedQuery<Household[]>("/households") ?? []);
  const [household, setHousehold] = createSignal("");
  const [householdCheck, setHouseholdCheck] = createSignal<string>();
  // "" is all profiles. Without the profiles the lock isn't offered.
  const [profiles, setProfiles] = createSignal<Profile[]>();
  const [lock, setLock] = createSignal("");
  const [waiting, setWaiting] = createSignal<Waiting>("no");
  const [paired, setPaired] = createSignal<Device>();
  const errorId = createUniqueId();
  const hintId = createUniqueId();

  // Watching GET /devices: a new watch (or unmounting) ends the old one.
  let watch = 0;
  let timer: ReturnType<typeof setTimeout> | undefined;
  function stopWatching() {
    watch++;
    if (timer !== undefined) clearTimeout(timer);
    timer = undefined;
  }
  // Set on unmount: answers that arrive later change nothing.
  let disposed = false;
  onCleanup(() => {
    disposed = true;
    stopWatching();
  });

  onMount(() => {
    // Without the list the select stays hidden; the server then answers
    // household_required if one has to be chosen. Shared with the page
    // (Devices lists the households too).
    fetchQuery<Household[]>("/households").then((hs) => {
      if (!disposed) setHouseholds(hs);
    }, () => {});
    if (props.chooseProfile) {
      fetchQuery<Profile[]>("/profiles").then((ps) => {
        if (!disposed) setProfiles(ps);
      }, () => {});
    }
  });

  const chooseHousehold = () => households().length > 1;
  /** The household the TV will join, once known. */
  const targetHousehold = (): number | undefined =>
    chooseHousehold() ? (household() === "" ? undefined : Number(household())) : households()[0]?.id;
  const lockProfiles = () => {
    const h = targetHousehold();
    return h === undefined ? [] : (profiles() ?? []).filter((p) => p.householdId === h);
  };

  function watchFor(known: Set<number>) {
    if (disposed) return;
    stopWatching();
    const my = watch;
    const until = Date.now() + pairWaitMs;
    setWaiting("yes");
    const check = async () => {
      let devices: Device[] | undefined;
      try {
        devices = await fetchQuery<Device[]>("/devices");
      } catch {
        // Try again at the next tick.
      }
      if (my !== watch || disposed) return;
      const found = devices?.find((d) => !known.has(d.id));
      if (found) {
        setWaiting("no");
        setPaired(found);
        props.onPaired(found);
        return;
      }
      if (Date.now() >= until) {
        setWaiting("timedOut");
        return;
      }
      timer = setTimeout(() => void check(), pairPollMs);
    };
    void check();
  }

  const action = createAction(async (c: string, householdId: number | undefined, lockedProfileId: number | undefined) => {
    const before = await fetchQuery<Device[]>("/devices");
    const body: { code: string; householdId?: number; lockedProfileId?: number } = { code: c };
    if (householdId !== undefined) body.householdId = householdId;
    if (lockedProfileId !== undefined) body.lockedProfileId = lockedProfileId;
    await api("POST", "/devices/claim", body);
    return new Set(before.map((d) => d.id));
  });

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    if (code().length !== codeLength) return;
    let householdId: number | undefined;
    if (chooseHousehold()) {
      if (household() === "") {
        setHouseholdCheck(t("errors.household_required"));
        return;
      }
      householdId = Number(household());
    }
    setHouseholdCheck(undefined);
    stopWatching();
    setWaiting("no");
    setPaired(undefined);
    const lockedProfileId = lock() !== "" && lockProfiles().some((p) => String(p.id) === lock()) ? Number(lock()) : undefined;
    const known = await action.run(code(), householdId, lockedProfileId);
    if (!known || disposed) return;
    setCode("");
    watchFor(known);
  }

  // Household errors show at the select, or at the code when it is hidden.
  const isHouseholdError = (code: string) => code === "household_required" || code === "household_not_found";
  const codeError = () => {
    const e = action.error();
    return e && !(chooseHousehold() && isHouseholdError(e.code)) ? errorText(e) : undefined;
  };
  const householdError = () => {
    const e = action.error();
    return householdCheck() ?? (e && isHouseholdError(e.code) ? errorText(e) : undefined);
  };

  return (
    <div class="pair">
      <form class="form pair-form" onSubmit={submit} novalidate>
        <Show when={chooseHousehold()}>
          <Select
            label={t("pair.household")}
            class="field-narrow"
            options={[{ value: "", label: t("pair.chooseHousehold") }, ...households().map((h) => ({ value: String(h.id), label: h.name }))]}
            value={household()}
            onChange={(v) => {
              setHousehold(v);
              setHouseholdCheck(undefined);
              setLock("");
            }}
            required
            error={householdError()}
          />
        </Show>
        <Show when={props.chooseProfile && lockProfiles().length > 0}>
          <Select
            label={t("devices.profileLock")}
            hint={t("devices.profileLockHint")}
            class="field-narrow"
            options={[{ value: "", label: t("devices.profileLockAll") }, ...lockProfiles().map((p) => ({ value: String(p.id), label: p.name }))]}
            value={lock()}
            onChange={setLock}
          />
        </Show>
        <div class="field">
          <span class="field-label" aria-hidden="true">
            {t("pair.code")}
          </span>
          <div class="pair-row">
            <CodeInput
              value={code()}
              onInput={setCode}
              label={t("pair.code")}
              describedBy={codeError() ? `${hintId} ${errorId}` : hintId}
              invalid={!!codeError()}
            />
            <Button type="submit" variant="primary" class="pair-submit" busy={action.pending()} disabled={code().length !== codeLength}>
              {t("pair.submit")}
            </Button>
          </div>
          <span class="field-hint" id={hintId}>
            {t("pair.hint")}
          </span>
          <ErrorText id={errorId} reserve>
            {codeError()}
          </ErrorText>
        </div>
      </form>
      <div role="status" class="pair-status">
        <Show when={waiting() === "yes"}>
          <p class="pair-waiting">
            <Spinner size={16} />
            {t("pair.waiting")}
          </p>
        </Show>
        <Show when={waiting() === "timedOut"}>
          <p class="pair-waiting">{t("pair.waitingTimeout")}</p>
        </Show>
        <Show when={paired()}>
          {(d) => (
            <div class="success-box">
              <Icon name="checkCircle" size={22} strokeWidth={2.5} />
              <span class="success-box-text">
                <span class="success-box-title">{t("pair.paired", { name: d().name })}</span>
                <span class="success-box-body">{t("pair.pairedBody")}</span>
              </span>
            </div>
          )}
        </Show>
      </div>
    </div>
  );
}
