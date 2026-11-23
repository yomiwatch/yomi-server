// A failed load with "Try again". Without data yet it gives the reason; when
// an older copy of the data is still shown below it (`stale`), it says that
// the data couldn't be refreshed, so a failed reload never goes unnoticed.
import { Show } from "solid-js";
import type { ApiError } from "../api/client";
import { errorText, t } from "../i18n";
import Button from "./Button";
import ErrorText from "./ErrorText";

export interface LoadErrorProps {
  /** The failure of the last load; nothing is rendered without it. */
  error: ApiError | undefined;
  /** An older copy of the data is still shown. */
  stale?: boolean;
  onRetry(): void;
}

export default function LoadError(props: LoadErrorProps) {
  return (
    <Show when={props.error}>
      {(e) => (
        <div class="form-actions">
          <ErrorText>{props.stale ? t("common.refreshFailed", { reason: errorText(e()) }) : errorText(e())}</ErrorText>
          <Button size="sm" onClick={() => props.onRetry()}>
            {t("common.retry")}
          </Button>
        </div>
      )}
    </Show>
  );
}
