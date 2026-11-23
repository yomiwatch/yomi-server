// An error message with the alert icon, announced when it appears
// (role="alert"). Renders nothing without text. Pass `id` to point an
// input's aria-describedby at it.
import { Show } from "solid-js";
import Icon from "./Icon";

export interface ErrorTextProps {
  /** The (already translated) message; nothing is rendered when empty. */
  children?: string;
  id?: string;
  class?: string;
}

export default function ErrorText(props: ErrorTextProps) {
  return (
    <Show when={props.children}>
      <span id={props.id} class={props.class ? `error-text ${props.class}` : "error-text"} role="alert">
        <Icon name="alert" size={16} />
        <span>{props.children}</span>
      </span>
    </Show>
  );
}
