// An error message with the alert icon, announced when it appears
// (role="alert"). Renders nothing without text, unless `reserve` is set:
// then an empty line keeps its place (under a field, so the form does not
// move when an error appears). Pass `id` to point an input's
// aria-describedby at it.
import { Show } from "solid-js";
import Icon from "./Icon";

export interface ErrorTextProps {
  /** The (already translated) message; nothing is rendered when empty. */
  children?: string;
  id?: string;
  class?: string;
  /** Always render the (empty) line, one line high: the field error slot. */
  reserve?: boolean;
}

export default function ErrorText(props: ErrorTextProps) {
  const cls = (base: string) => (props.class ? `${base} ${props.class}` : base);
  const message = (id?: string) => (
    <Show when={props.children}>
      <span id={id} class={props.reserve ? "error-text" : cls("error-text")} role="alert">
        <Icon name="alert" size={16} />
        <span>{props.children}</span>
      </span>
    </Show>
  );
  if (!props.reserve) return message(props.id);
  // The slot stays; the alert inside it appears (and is announced) with the text.
  return (
    <span id={props.id} class={cls("field-error")}>
      {message()}
    </span>
  );
}
