// The link of an invitation or a password link, to pass on (web and mobile invite): a read-only field with Copy next to it, Share
// (only where the browser has navigator.share) and Show QR code. The QR
// code is always drawn but shown only when asked for, except on a phone, where
// it sits inline (see household.css). The server shows the link only now, so
// the caller closes it with `onDone` and never by the backdrop. How long the
// link is valid comes from the server's expiresAt. The caller wraps this in a Dialog.
import { createSignal, onCleanup, Show, type JSX } from "solid-js";
import { qrMatrix, qrPath } from "@yomiwatch/sdk/qr";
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
  let input!: HTMLInputElement;
  let resetTimer: ReturnType<typeof setTimeout> | undefined;
  onCleanup(() => clearTimeout(resetTimer));

  /** "Copied" shows on the button for a moment, then it says "Copy" again. */
  function flashCopied() {
    setCopy("copied");
    clearTimeout(resetTimer);
    resetTimer = setTimeout(() => setCopy("idle"), 2000);
  }

  const canShare = typeof navigator.share === "function";
  const until = () => dateText(props.expiresAt);
  const qr = () => qrOf(props.url);

  function selectAll() {
    input.focus();
    input.setSelectionRange(0, input.value.length);
  }

  /** The older copy command on the selected field: it also works over plain http, where navigator.clipboard is missing. */
  function copySelected(): boolean {
    selectAll();
    try {
      return document.execCommand("copy");
    } catch {
      return false;
    }
  }

  async function copyLink() {
    try {
      if (!navigator.clipboard) throw new Error("no clipboard");
      await navigator.clipboard.writeText(props.url);
      flashCopied();
    } catch {
      if (copySelected()) flashCopied();
      else setCopy("manual");
    }
  }

  async function shareLink() {
    try {
      await navigator.share({ title: t("share.title"), url: props.url });
    } catch {
      // Cancelled or refused: the link is still here.
    }
  }

  return (
    <div class="share">
      <div class="share-box">
        <p class="share-made">
          <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" aria-hidden="true">
            <path d="M5 12l5 5 9-10" />
          </svg>
          {t("share.created", { date: until() })}
        </p>
        <div class="share-link">
          <input
            ref={input}
            class="input share-input"
            aria-label={t("share.link")}
            value={props.url}
            readOnly
            autocomplete="off"
            spellcheck={false}
            onFocus={() => selectAll()}
          />
          <Button class="share-copy" data-autofocus onClick={() => void copyLink()}>
            <span class="share-copy-label" classList={{ gone: copy() === "copied" }}>
              {t("share.copy")}
            </span>
            <span class="share-copy-label share-copied" classList={{ gone: copy() !== "copied" }} aria-hidden="true">
              <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5">
                <path d="M5 12l5 5 9-10" />
              </svg>
              {t("share.copied")}
            </span>
          </Button>
        </div>
        <div class="sr-only" role="status">
          <Show when={copy() === "copied"}>{t("share.copied")}</Show>
        </div>
        <Show when={copy() === "manual"}>
          <div class="share-status" role="alert">{t("share.copyManual")}</div>
        </Show>
        <div class="share-actions">
          <Show when={canShare}>
            <Button variant="outline" onClick={() => void shareLink()}>
              {t("share.share")}
            </Button>
          </Show>
          <Button variant="outline" class="share-qr-toggle" aria-expanded={showQr()} onClick={() => setShowQr((s) => !s)}>
            <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true">
              <path d="M4 8V5a1 1 0 0 1 1-1h3M16 4h3a1 1 0 0 1 1 1v3M20 16v3a1 1 0 0 1-1 1h-3M8 20H5a1 1 0 0 1-1-1v-3" />
              <rect x="8" y="8" width="8" height="8" rx="1" />
            </svg>
            {t(showQr() ? "share.qrHide" : "share.qr")}
          </Button>
        </div>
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
        <Button class="share-done" onClick={() => props.onDone()}>
          {t("share.done")}
        </Button>
      </div>
    </div>
  );
}
