// The overview on the title page: a few lines (CSS line clamp), with "More"
// to show the rest and "Less" to fold it again. The button is there only
// while the text is cut off.
import { createEffect, createSignal, createUniqueId, on, onCleanup, Show } from "solid-js";
import { t } from "../i18n";

export function Overview(props: { text: string }) {
  const id = createUniqueId();
  const [expanded, setExpanded] = createSignal(false);
  const [clipped, setClipped] = createSignal(false);
  let el!: HTMLParagraphElement;
  const measure = () => {
    if (!expanded()) setClipped(el.scrollHeight > el.clientHeight + 1);
  };
  // A new text (another title) starts folded.
  createEffect(
    on(
      () => props.text,
      () => {
        setExpanded(false);
        measure();
      },
    ),
  );
  if (typeof ResizeObserver !== "undefined") {
    const ro = new ResizeObserver(measure);
    queueMicrotask(() => ro.observe(el));
    onCleanup(() => ro.disconnect());
  }
  return (
    <>
      <p ref={el} id={id} class="banner-overview" classList={{ "banner-overview-open": expanded() }}>
        {props.text}
      </p>
      <Show when={clipped() || expanded()}>
        <button type="button" class="banner-more" aria-expanded={expanded()} aria-controls={id} onClick={() => setExpanded(!expanded())}>
          {expanded() ? t("detail.overviewLess") : t("detail.overviewMore")}
        </button>
      </Show>
    </>
  );
}
