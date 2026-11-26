import type { JSX } from "solid-js";
import { t } from "../i18n";

export function Spinner(): JSX.Element {
  return <span class="spinner" role="status" aria-label={t("app.loading")} />;
}
