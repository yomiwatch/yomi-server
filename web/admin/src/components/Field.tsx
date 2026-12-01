// A labelled text input with an optional hint and error. The label, hint and
// error are wired to the input (for, aria-describedby, aria-invalid); the
// error line is reserved, so the form does not move when one appears.
// Autocomplete is off unless `autocomplete` says otherwise (only the sign-in
// form and new passwords do). `action` (e.g. a Copy button) sits right of
// the input in one row, exactly as tall. Every other prop goes to the <input>.
import { createUniqueId, splitProps, type JSX } from "solid-js";
import ErrorText from "./ErrorText";

export interface FieldProps extends JSX.InputHTMLAttributes<HTMLInputElement> {
  label: string;
  hint?: string;
  /** Translated error text; marks the input invalid. */
  error?: string;
  /** Class of the wrapping element. */
  class?: string;
  /** A button right of the input, as tall as it (an .input-group). */
  action?: JSX.Element;
}

export default function Field(props: FieldProps) {
  const [local, rest] = splitProps(props, ["label", "hint", "error", "class", "id", "action"]);
  const id = local.id ?? createUniqueId();
  const hintId = `${id}-hint`;
  const errorId = `${id}-error`;
  const describedBy = () => [local.hint ? hintId : "", local.error ? errorId : ""].filter(Boolean).join(" ") || undefined;
  const input = () => (
    <input
      class="input"
      autocomplete="off"
      {...rest}
      id={id}
      aria-describedby={describedBy()}
      aria-invalid={local.error ? "true" : undefined}
    />
  );
  return (
    <div class={local.class ? `field ${local.class}` : "field"}>
      <label class="field-label" for={id}>
        {local.label}
      </label>
      {local.action ? (
        <div class="input-group">
          {input()}
          {local.action}
        </div>
      ) : (
        input()
      )}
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
