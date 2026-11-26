// The link of an invitation or a password link, to pass on (WebUitnodigen,
// MobielUitnodigen): a read-only field with Kopiëren, Delen (only where the
// browser has navigator.share), QR-code tonen and Mailen (mailto:). The QR
// code is always drawn but shown only when asked for, except on a phone, where
// it sits inline (see household.css). The server shows the link only now, so
// the caller closes it with `onDone` and never by the backdrop. How long the
// link is valid comes from the server's expiresAt. The caller wraps this in a Dialog.
import { createSignal, createUniqueId, Show, type JSX } from "solid-js";
import { qrMatrix, qrPath } from "@shared/qr";
import { lang, t } from "../i18n";
import { Button } from "../ui/Button";

export interface ShareLinkProps {
  url: string;
  /** Who it is for (an invitation's label, a username). */
  label: string;
  /** When the link stops working (the server's expiresAt). */
  expiresAt: string;
  /** True for an invitation (it can be revoked); false for a password link, which cannot. */
  revocable: boolean;
  onDone(): void;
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

function dateText(iso: string): string {
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? "" : d.toLocaleDateString(lang(), { day: "numeric", month: "long", year: "numeric" });
}

export function ShareLink(props: ShareLinkProps): JSX.Element {
  const [copy, setCopy] = createSignal<CopyState>("idle");
  const [showQr, setShowQr] = createSignal(false);
  const fieldId = createUniqueId();
  let input!: HTMLInputElement;

  const canShare = typeof navigator.share === "function";
  const until = () => dateText(props.expiresAt);
  const qr = () => qrOf(props.url);
  const mailHref = () =>
    `mailto:?subject=${encodeURIComponent(t("share.mailSubject"))}&body=${encodeURIComponent(t("share.mailBody", { url: props.url, date: until() }))}`;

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
      await navigator.share({ title: t("share.mailSubject"), url: props.url });
    } catch {
      // Cancelled or refused: the link is still here.
    }
  }

  return (
    <div class="share">
      <p class="share-made">{t("share.created", { date: until() })}</p>
      <div class="share-link">
        <div class="field">
          <label for={fieldId}>{t("share.link")}</label>
          <input
            ref={input}
            id={fieldId}
            class="input share-input"
            value={props.url}
            readOnly
            autocomplete="off"
            spellcheck={false}
            onFocus={() => selectAll()}
          />
        </div>
      </div>
      <div class="share-status" role="status">
        <Show when={copy() === "copied"}>{t("share.copied")}</Show>
        <Show when={copy() === "manual"}>{t("share.copyManual")}</Show>
      </div>
      <div class="share-actions">
        <Button variant="outline" data-autofocus onClick={() => void copyLink()}>
          {t("share.copy")}
        </Button>
        <Show when={canShare}>
          <Button variant="outline" onClick={() => void shareLink()}>
            {t("share.share")}
          </Button>
        </Show>
        <Button variant="outline" class="share-qr-toggle" aria-expanded={showQr()} onClick={() => setShowQr((s) => !s)}>
          {t(showQr() ? "share.qrHide" : "share.qr")}
        </Button>
        <a class="btn btn-outline" href={mailHref()}>
          {t("share.mail")}
        </a>
      </div>
      <Show when={qr()}>
        {(code) => (
          <div class="share-qr" classList={{ open: showQr() }}>
            <p class="share-qr-note">{t("share.nextToYou", { label: props.label })}</p>
            <svg
              class="share-qr-code"
              role="img"
              aria-label={t("share.qrAlt")}
              viewBox={`0 0 ${code().size} ${code().size}`}
              shape-rendering="crispEdges"
            >
              <rect width={code().size} height={code().size} fill="#fff" />
              <path d={code().path} fill="#000" />
            </svg>
          </div>
        )}
      </Show>
      <p class="share-note">{t(props.revocable ? "share.mobileNote" : "share.mobileNoteLink")}</p>
      <div class="dialog-actions">
        <Button onClick={() => props.onDone()}>{t("share.done")}</Button>
      </div>
    </div>
  );
}
