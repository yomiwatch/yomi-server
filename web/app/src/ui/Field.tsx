import { createUniqueId, splitProps, type JSX } from "solid-js";

type Props = Omit<JSX.InputHTMLAttributes<HTMLInputElement>, "id"> & { label: string };

/** A labelled text input. */
export function Field(props: Props): JSX.Element {
  const id = createUniqueId();
  const [own, rest] = splitProps(props, ["label", "class"]);
  return (
    <div class="field">
      <label for={id}>{own.label}</label>
      <input id={id} {...rest} class={`input ${own.class ?? ""}`} />
    </div>
  );
}
