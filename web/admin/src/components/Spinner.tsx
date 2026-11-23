// A small rotating arc (amber, as on the canvas). Decorative unless `label`
// is given, in which case it is a status that screen readers announce.
import { t } from "../i18n";

export interface SpinnerProps {
  /** px, default 18. */
  size?: number;
  /** Announce as a loading status with this text (true: the generic "Loading…"). */
  label?: string | true;
  class?: string;
}

export default function Spinner(props: SpinnerProps) {
  const label = () => (props.label === true ? t("common.loading") : props.label);
  return (
    <span
      class={props.class ? `spinner ${props.class}` : "spinner"}
      role={label() ? "status" : undefined}
      aria-hidden={label() ? undefined : "true"}
    >
      <svg width={props.size ?? 18} height={props.size ?? 18} viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" aria-hidden="true">
        <path d="M12 3a9 9 0 1 1-9 9" />
      </svg>
      {label() && <span class="sr-only">{label()}</span>}
    </span>
  );
}
