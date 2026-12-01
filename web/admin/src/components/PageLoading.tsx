// The loading state of a page (or of a section of one): a spinner centred in
// the content area with some room around it. It fades in only after a short
// delay (CSS), so a fast load shows nothing at all; screen readers still hear
// "Loading…" (a status). Not for spinners in buttons or next to a field.
import Spinner from "./Spinner";

export interface PageLoadingProps {
  /** A section of a page: less room around it. */
  compact?: boolean;
}

export default function PageLoading(props: PageLoadingProps) {
  return (
    <div class={props.compact ? "page-loading page-loading-compact" : "page-loading"}>
      <Spinner size={props.compact ? 22 : 28} label />
    </div>
  );
}
