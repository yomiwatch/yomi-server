import { createUniqueId, type JSX } from "solid-js";

/** A titled, horizontally scrolling row of cards. */
export function Row(props: { title: string; wide?: boolean; children: JSX.Element }): JSX.Element {
  const id = createUniqueId();
  return (
    <section class="row" aria-labelledby={id}>
      <h2 id={id} class="row-title">
        {props.title}
      </h2>
      <ul class="row-list" classList={{ "row-list-wide": props.wide }}>
        {props.children}
      </ul>
    </section>
  );
}
