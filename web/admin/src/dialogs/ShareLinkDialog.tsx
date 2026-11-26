// The link of an invitation or a password link, to pass on (canvas
// "WebUitnodigen"): read-only field with "Copy" (navigator.clipboard; when
// that fails the text is selected with a hint to press Ctrl+C / Cmd+C),
// "Share" (navigator.share, only where the browser has it), "Show QR code"
// (drawn here, see qr.ts) and "Email" (a mailto: link). The server shows the
// link only now (or after a reissue), so the dialog closes with "Done",
// Escape or its close button, never by the backdrop. How long the link is
// valid comes from the server (expiresAt): a reissued invitation keeps its
// original expiry.
// Mount it while it should be open.
import { createSignal, createUniqueId, Show } from "solid-js";
import { serverInfo } from "../auth";
import Button from "../components/Button";
import Dialog from "../components/Dialog";
import Field from "../components/Field";
import Icon from "../components/Icon";
import { longDate } from "../events";
import { t } from "../i18n";
import { qrMatrix, qrPath } from "@shared/qr";

export interface ShareLinkDialogProps {
  /** An invitation, or a link to choose a new password. */
  kind: "invite" | "password";
  /** Who it is for (the invitation's label, the username). */
  name: string;
  url: string;
  /** When the link stops working (the server's expiresAt). */
  expiresAt: string;
  onClose(): void;
}

type CopyState = "idle" | "copied" | "manual";

/** The QR code as an SVG path in module units, or undefined when the link is too long. */
function qrOf(url: string): { path: string; size: number } | undefined {
  try {
    const m = qrMatrix(url);
    return { path: qrPath(m), size: m.length + 8 };
  } catch {
    return undefined;
  }
}

export default function ShareLinkDialog(props: ShareLinkDialogProps) {
  const [copy, setCopy] = createSignal<CopyState>("idle");
  const [showQr, setShowQr] = createSignal(false);
  const fieldId = createUniqueId();
  let input!: HTMLInputElement;

  const invite = () => props.kind === "invite";
  const canShare = typeof navigator.share === "function";
  const qr = () => (showQr() ? qrOf(props.url) : undefined);
  const until = () => longDate(props.expiresAt);

  const mailHref = () => {
    const server = serverInfo().serverName || "Yomi";
    const subject = t(invite() ? "share.mailInviteSubject" : "share.mailPasswordSubject", { server });
    const body = t(invite() ? "share.mailInviteBody" : "share.mailPasswordBody", { server, url: props.url, until: until() });
    return `mailto:?subject=${encodeURIComponent(subject)}&body=${encodeURIComponent(body)}`;
  };

  function selectAll() {
    input.focus();
    input.setSelectionRange(0, input.value.length);
  }

  async function copyLink() {
    try {
      if (!navigator.clipboard) throw new Error("no clipboard");
      await navigator.clipboard.writeText(props.url);
      setCopy("copied");
    } catch {
      selectAll();
      setCopy("manual");
    }
  }

  async function shareLink() {
    try {
      await navigator.share({ title: t(invite() ? "share.inviteTitle" : "share.passwordTitle"), url: props.url });
    } catch {
      // Cancelled or refused: nothing to do, the link is still here.
    }
  }

  return (
    <Dialog
      open
      title={t(invite() ? "share.inviteTitle" : "share.passwordTitle")}
      onClose={() => props.onClose()}
      footer={
        <Button variant="primary" onClick={() => props.onClose()}>
          {t("share.done")}
        </Button>
      }
    >
      <div class="form">
        <p class="dialog-message">{t(invite() ? "share.inviteIntro" : "share.passwordIntro", { name: props.name })}</p>
        <p class="success-text share-made">
          <Icon name="checkCircle" size={18} />
          {t("share.made", { until: until() })}
        </p>
        <div class="temp-password">
          <Field
            ref={input}
            id={fieldId}
            class="field-mono temp-password-field"
            label={t("share.link")}
            value={props.url}
            readOnly
            autocomplete="off"
            spellcheck={false}
            onFocus={() => selectAll()}
          />
          <Button variant="secondary" class="temp-password-copy" data-autofocus onClick={() => void copyLink()}>
            {t("share.copy")}
          </Button>
        </div>
        <div role="status" class="temp-password-status">
          <Show when={copy() === "copied"}>
            <span class="success-text">
              <Icon name="check" size={16} />
              {t("share.copied")}
            </span>
          </Show>
          <Show when={copy() === "manual"}>
            <span class="field-hint">{t("share.copyManual")}</span>
          </Show>
        </div>
        <div class="row-actions">
          <Show when={canShare}>
            <Button onClick={() => void shareLink()}>{t("share.share")}</Button>
          </Show>
          <Button aria-expanded={showQr() ? "true" : "false"} onClick={() => setShowQr((s) => !s)}>
            <Icon name="qr" size={16} />
            {t(showQr() ? "share.hideQr" : "share.showQr")}
          </Button>
          <a class="btn btn-secondary" href={mailHref()}>
            {t("share.mail")}
          </a>
        </div>
        <Show when={showQr()}>
          <Show when={qr()} fallback={<p class="field-hint">{t("share.qrTooLong")}</p>}>
            {(code) => (
              <svg
                class="qr-code"
                role="img"
                aria-label={t("share.qr")}
                viewBox={`0 0 ${code().size} ${code().size}`}
                shape-rendering="crispEdges"
              >
                <rect width={code().size} height={code().size} fill="#fff" />
                <path d={code().path} fill="#000" />
              </svg>
            )}
          </Show>
        </Show>
        <p class="notice">
          <Icon name="alert" size={18} />
          <span>{t("share.once")}</span>
        </p>
      </div>
    </Dialog>
  );
}
