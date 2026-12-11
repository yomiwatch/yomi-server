// The subtitle providers of Settings → Subtitles, one row each in the order
// they are tried: up/down buttons, the name and its state (not available,
// not set up, downloads left), the on/off switch and "Set up". The order
// and the switches are the page's input (saved with its Save bar); "Set up"
// opens the provider's dialog.
import { createUniqueId, For } from "solid-js";
import type { Provider, SubtitleProvider } from "../api/types";
import { t } from "../i18n";
import Button from "./Button";
import Switch from "./Switch";

export interface ProviderListProps {
  /** Provider ids in the order shown. */
  order: string[];
  /** The provider of an id, with its switch as the page has it. */
  provider: (id: string) => SubtitleProvider;
  onToggle: (id: string, on: boolean) => void;
  /** Moves a provider one place up (-1) or down (+1). */
  onMove: (id: string, by: -1 | 1) => void;
  onSetUp: (p: SubtitleProvider) => void;
}

/** The state of a provider in its row. */
export function providerState(p: Pick<Provider, "available" | "configured" | "quota" | "remaining">): string {
  if (!p.available) return t("subprovider.unavailable");
  if (!p.configured) return t("subprovider.notSetUp");
  if (p.quota && p.remaining !== null) return t("subprovider.left", { count: p.remaining });
  return t("subprovider.ready");
}

export default function ProviderList(props: ProviderListProps) {
  return (
    <ul class="provider-list">
      <For each={props.order}>
        {(id, i) => {
          const nameId = createUniqueId();
          const p = () => props.provider(id);
          function move(e: MouseEvent & { currentTarget: HTMLButtonElement }, by: -1 | 1) {
            const btn = e.currentTarget;
            props.onMove(id, by);
            // At the top or bottom now: the focus goes to the other button.
            if (btn.disabled) btn.parentElement?.querySelector<HTMLButtonElement>("button:not(:disabled)")?.focus();
          }
          return (
            <li class="provider-row">
              <div class="provider-move">
                <button
                  type="button"
                  class="icon-button"
                  aria-label={t("subprovider.moveUp", { name: p().name })}
                  disabled={i() === 0}
                  onClick={(e) => move(e, -1)}
                >
                  ▲
                </button>
                <button
                  type="button"
                  class="icon-button"
                  aria-label={t("subprovider.moveDown", { name: p().name })}
                  disabled={i() === props.order.length - 1}
                  onClick={(e) => move(e, 1)}
                >
                  ▼
                </button>
              </div>
              <div class="provider-text">
                <span class="provider-name" id={nameId}>
                  {p().name}
                </span>
                <span class="field-hint" id={`${nameId}-state`}>
                  {providerState(p())}
                </span>
              </div>
              <Switch
                labelledBy={nameId}
                describedBy={`${nameId}-state`}
                checked={p().enabled}
                disabled={!p().available}
                onChange={(on) => props.onToggle(id, on)}
              />
              <Button size="sm" aria-describedby={nameId} onClick={() => props.onSetUp(p())}>
                {t("subprovider.setUp")}
              </Button>
            </li>
          );
        }}
      </For>
    </ul>
  );
}
