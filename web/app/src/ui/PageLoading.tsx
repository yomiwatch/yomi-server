import type { JSX } from "solid-js";
import { Spinner } from "./Spinner";

/** The loading state of a page: a centred spinner that only fades in after a moment, so a quick load shows nothing. */
export function PageLoading(): JSX.Element {
  return (
    <div class="page-loading">
      <Spinner />
    </div>
  );
}
