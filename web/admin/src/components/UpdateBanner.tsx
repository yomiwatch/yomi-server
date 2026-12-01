// The banner on Overview for a newer Yomi: the version, its highlights (at
// most five), a link to the release notes and the step for this install
// (a command with a copy button, or a few words naming the screens to use).
import { createSignal, For, onCleanup, Show, type JSX } from "solid-js";
import type { InstallKind, UpdateInfo } from "../api/types";
import { t, tParts } from "../i18n";
import Button from "./Button";
import Icon from "./Icon";

/** Where the docs explain updating. */
export const updateDocsUrl = "https://yomi.watch/docs/main/updating";
const maxHighlights = 5;
/** How long the Copy button says "Copied". */
export const copiedMs = 2_000;

const commands: Partial<Record<InstallKind, string>> = {
  docker: "docker compose pull && docker compose up -d",
  linux: "sudo yomi-server update",
};

const em = (key: string) => <em>{t(key)}</em>;

/** A prerelease ("test version"): its version has a "-", as in 1.3.0-rc.1. */
export const isPrerelease = (version: string) => version.includes("-");

/**
 * The step for an install kind; the screen names in it are emphasised. A
 * container install of a test version gets the image tag to set instead
 * (its "latest" tag only follows stable releases); Linux keeps the command,
 * which installs a newer test version on a test version.
 */
export function Step(props: { install: InstallKind; version?: string }): JSX.Element {
  const containerTest = () => props.install !== "linux" && props.version !== undefined && isPrerelease(props.version);
  return (
    <Show when={containerTest()} fallback={<NormalStep install={props.install} />}>
      <p>{tParts("update.step.prerelease", { version: <code>{props.version}</code>, latest: <code>latest</code> })}</p>
    </Show>
  );
}

function NormalStep(props: { install: InstallKind }): JSX.Element {
  const [copied, setCopied] = createSignal(false);
  let timer: ReturnType<typeof setTimeout> | undefined;
  onCleanup(() => clearTimeout(timer));

  async function copy(cmd: string) {
    try {
      await navigator.clipboard.writeText(cmd);
    } catch {
      return;
    }
    clearTimeout(timer);
    setCopied(true);
    timer = setTimeout(() => setCopied(false), copiedMs);
  }

  return (
    <>
      <Show when={commands[props.install]}>
        {(cmd) => (
          <div class="update-command">
            <code class="code-box-text">{cmd()}</code>
            <Button variant="secondary" size="sm" onClick={() => void copy(cmd())}>
              {copied() ? t("share.copied") : t("share.copy")}
            </Button>
          </div>
        )}
      </Show>
      <Show when={props.install === "unraid"}>
        <p>{tParts("update.step.unraid", { docker: em("update.ui.docker"), check: em("update.ui.checkForUpdates"), apply: em("update.ui.applyUpdate") })}</p>
      </Show>
      <Show when={props.install === "synology"}>
        <p>
          {tParts("update.step.synology", {
            manager: em("update.ui.containerManager"),
            project: em("update.ui.project"),
            action: em("update.ui.actionBuild"),
          })}
        </p>
      </Show>
    </>
  );
}

export default function UpdateBanner(props: { update: UpdateInfo; install: InstallKind }) {
  const id = `update-${props.update.version}`;
  return (
    <section class="notice update-banner" aria-labelledby={id}>
      <Icon name="refresh" size={18} />
      <div class="update-body">
        <h2 id={id}>{t("update.title", { version: props.update.version })}</h2>
        <Show when={props.update.highlights.length > 0}>
          <ul class="update-highlights">
            <For each={props.update.highlights.slice(0, maxHighlights)}>{(h) => <li>{h}</li>}</For>
          </ul>
        </Show>
        <Step install={props.install} version={props.update.version} />
        <p class="update-links">
          <Show when={/^https:\/\//i.test(props.update.notes)}>
            <a href={props.update.notes} target="_blank" rel="noopener noreferrer">
              {t("update.whatsNew")}
            </a>
          </Show>
          <a href={updateDocsUrl} target="_blank" rel="noopener noreferrer">
            {t("update.howTo")}
          </a>
        </p>
      </div>
    </section>
  );
}

/** Yomi Connect refuses this server: it needs a newer Yomi. */
export function ServerTooOldNotice(props: { install: InstallKind }) {
  return (
    <section class="notice update-banner" aria-labelledby="server-too-old">
      <Icon name="alert" size={18} />
      <div class="update-body">
        <h2 id="server-too-old">{t("update.serverTooOld")}</h2>
        <Step install={props.install} />
        <p class="update-links">
          <a href={updateDocsUrl} target="_blank" rel="noopener noreferrer">
            {t("update.howTo")}
          </a>
        </p>
      </div>
    </section>
  );
}
