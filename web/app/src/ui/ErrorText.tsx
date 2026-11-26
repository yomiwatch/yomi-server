import { Show, type JSX } from "solid-js";
import { ApiError } from "@core/api/errors";
import { errorText, t } from "../i18n";

/** The text for a failed request: the server's code translated, else "can't reach your server". */
export function failureText(e: unknown): string {
  return e instanceof ApiError ? errorText(e.code) : t("errors.network");
}

/** An alert shown in place; nothing while `message` is empty. */
export function ErrorText(props: { message: string | null | undefined }): JSX.Element {
  return (
    <Show when={props.message}>
      <p class="error-text" role="alert">
        {props.message}
      </p>
    </Show>
  );
}
