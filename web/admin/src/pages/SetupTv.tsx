// First start, step 4 (canvas "BeheerInstellenTv"), only after an address
// was chosen in step 3: pair a TV. "Done" and
// "Later" both finish the first start (PUT /settings {onboardingDone: true})
// and go to the overview. Reached without an address (a deep link, Back
// after "Set up later") it leads back to the address step.
import { useNavigate } from "@solidjs/router";
import { createSignal, For, onMount } from "solid-js";
import { api } from "../api/client";
import { loadSettings } from "../settings";
import { setOnboardingDone } from "../auth";
import AuthFrame from "../components/AuthFrame";
import Button from "../components/Button";
import ErrorText from "../components/ErrorText";
import PairForm from "../components/PairForm";
import { createAction } from "../forms";
import { errorText, t, tParts } from "../i18n";

export default function SetupTv() {
  const navigate = useNavigate();
  const [which, setWhich] = createSignal<"done" | "later">();
  // Pairing needs an address: without one, step 3 comes first.
  onMount(async () => {
    try {
      // Usually what step 3 just saved (shared copy: settings.ts), no request.
      const s = await loadSettings();
      if (s.addressMode === "unset" && s.customUrlSource !== "env") navigate("/setup/address", { replace: true });
    } catch {
      // Unknown: stay; pairing itself says what's wrong.
    }
  });

  const finish = createAction(() => api("PUT", "/settings", { onboardingDone: true }));

  // The clicked one shows it is busy; the other one is disabled meanwhile.
  const busy = (button: "done" | "later") => finish.pending() && which() === button;
  const blocked = (button: "done" | "later") => finish.pending() && which() !== button;

  async function done(button: "done" | "later") {
    setWhich(button);
    await finish.run();
    if (finish.error()) return;
    setOnboardingDone(true);
    navigate("/");
  }

  const steps = () => [
    tParts("setupTv.step1", { app: <strong>{t("setupTv.app")}</strong> }),
    t("setupTv.step2"),
    t("setupTv.step3"),
  ];

  return (
    <AuthFrame
      step={4}
      xwide
      title={t("setupTv.title")}
      intro={t("setupTv.intro")}
      footer={
        <>
          <button type="button" class="link-quiet" aria-busy={busy("later") ? "true" : undefined}
            aria-disabled={busy("later") ? "true" : undefined}
            disabled={blocked("later")}
            onClick={() => void done("later")}>
            {t("setupTv.later")}
          </button>
          <Button variant="primary" class="btn-lg" busy={busy("done")} disabled={blocked("done")} onClick={() => void done("done")}>
            {t("setupTv.done")}
          </Button>
          <ErrorText class="auth-footer-error">{finish.error() ? errorText(finish.error()!) : undefined}</ErrorText>
        </>
      }
    >
      <ol class="instructions">
        <For each={steps()}>
          {(text, i) => (
            <li>
              <span class="instruction-number">{i() + 1}</span>
              <span class="instruction-text">{text}</span>
            </li>
          )}
        </For>
      </ol>
      <PairForm onPaired={() => {}} />
    </AuthFrame>
  );
}
