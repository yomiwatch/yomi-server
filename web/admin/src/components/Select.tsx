// A labelled <select> with an optional hint and error, wired like Field
// (reserved error line, autocomplete off).
import { createUniqueId, For, splitProps, type JSX } from "solid-js";
import ErrorText from "./ErrorText";

export interface SelectOption {
  value: string;
  label: string;
  /** Language of the label when it differs from the page (e.g. "Nederlands"). */
  lang?: string;
}

export interface SelectProps extends Omit<JSX.SelectHTMLAttributes<HTMLSelectElement>, "onChange" | "value"> {
  label: string;
  options: SelectOption[];
  value: string;
  onChange: (value: string) => void;
  hint?: string;
  error?: string;
  class?: string;
}

export default function Select(props: SelectProps) {
  const [local, rest] = splitProps(props, ["label", "options", "value", "onChange", "hint", "error", "class", "id"]);
  const id = local.id ?? createUniqueId();
  const hintId = `${id}-hint`;
  const errorId = `${id}-error`;
  const describedBy = () => [local.hint ? hintId : "", local.error ? errorId : ""].filter(Boolean).join(" ") || undefined;
  return (
    <div class={local.class ? `field ${local.class}` : "field"}>
      <label class="field-label" for={id}>
        {local.label}
      </label>
      <select
        class="input select"
        autocomplete="off"
        {...rest}
        id={id}
        aria-describedby={describedBy()}
        aria-invalid={local.error ? "true" : undefined}
        onChange={(e) => local.onChange(e.currentTarget.value)}
      >
        <For each={local.options}>
          {(o) => (
            <option value={o.value} lang={o.lang} selected={o.value === local.value}>
              {o.label}
            </option>
          )}
        </For>
      </select>
      {local.hint && (
        <span class="field-hint" id={hintId}>
          {local.hint}
        </span>
      )}
      <ErrorText id={errorId} reserve>
        {local.error}
      </ErrorText>
    </div>
  );
}
