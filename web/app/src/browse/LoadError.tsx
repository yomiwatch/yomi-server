import type { JSX } from "solid-js";
import { t } from "../i18n";
import { Button } from "../ui/Button";
import { ErrorText, failureText } from "../ui/ErrorText";

/** A failed load: the message, and a button to try again. */
export function LoadError(props: { error: unknown; retry: () => void }): JSX.Element {
  return (
    <div class="load-error">
      <ErrorText message={failureText(props.error)} />
      <Button variant="outline" onClick={() => props.retry()}>
        {t("common.retry")}
      </Button>
    </div>
  );
}
