// The error `address_not_set` (no address chosen yet, so no link can be
// made): the message with a link to Settings, where the address is chosen.
import { A } from "@solidjs/router";
import { tParts, t } from "../i18n";
import Icon from "./Icon";

export default function AddressNotSet() {
  return (
    <p class="error-text" role="alert">
      <Icon name="alert" size={16} />
      <span>{tParts("users.addressNotSet", { settings: <A href="/settings/network">{t("nav.settings")}</A> })}</span>
    </p>
  );
}
