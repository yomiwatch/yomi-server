// A radio choice with a title and a hint (Settings, the first-start address
// step). Put several in a `.radio-group` with role="radiogroup".
import type { JSX } from "solid-js";

export interface RadioCardProps {
  name: string;
  checked: boolean;
  title: string;
  hint: string;
  disabled?: boolean;
  onSelect: () => void;
}

export default function RadioCard(props: RadioCardProps): JSX.Element {
  return (
    <label class="radio-row">
      <input
        type="radio"
        autocomplete="off"
        name={props.name}
        checked={props.checked}
        disabled={props.disabled}
        onChange={() => props.onSelect()}
      />
      <span class="radio-text">
        <span class="radio-title">{props.title}</span>
        <span class="radio-hint">{props.hint}</span>
      </span>
    </label>
  );
}
