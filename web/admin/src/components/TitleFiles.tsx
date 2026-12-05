// The Files block of a title or an episode: per file its path, size,
// resolution, duration, audio and subtitle tracks, or the problem that
// keeps it from playing. The file the TV plays gets a chip.
import { For, Show } from "solid-js";
import type { TitleFile } from "../api/types";
import { t } from "../i18n";
import { audioText, formatDuration, formatResolution, formatSize, subtitleText } from "../titleFormat";

export default function TitleFiles(props: { files: TitleFile[] }) {
  return (
    <ul class="title-files">
      <For each={props.files}>
        {(f) => (
          <li class="title-file">
            <div class="title-file-head">
              <code class="title-file-path">{f.path}</code>
              <Show when={f.playable}>
                <span class="title-chip">{t("title.playable")}</span>
              </Show>
            </div>
            <p class="title-file-meta">
              {[formatSize(f.size), formatResolution(f.video), f.durationS > 0 ? formatDuration(f.durationS) : ""].filter(Boolean).join(" · ")}
            </p>
            <Show
              when={f.problem === ""}
              fallback={
                <p class="title-file-problem" role="alert">
                  {t("title.problem", { problem: f.problem })}
                </p>
              }
            >
              <dl class="title-tracks">
                <dt>{t("title.audio")}</dt>
                <dd>
                  <Show when={f.audio.length > 0} fallback={t("title.noSubtitles")}>
                    <ul>
                      <For each={f.audio}>{(a) => <li>{audioText(a)}</li>}</For>
                    </ul>
                  </Show>
                </dd>
                <dt>{t("title.subtitles")}</dt>
                <dd>
                  <Show when={f.subtitles.length > 0} fallback={t("title.noSubtitles")}>
                    <ul>
                      <For each={f.subtitles}>{(s) => <li>{subtitleText(s)}</li>}</For>
                    </ul>
                  </Show>
                </dd>
              </dl>
            </Show>
          </li>
        )}
      </For>
    </ul>
  );
}
