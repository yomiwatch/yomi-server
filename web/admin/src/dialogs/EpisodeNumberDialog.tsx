// "Set episode number": say which season and episode a file with an unusable
// name is → PUT /episodes/{id}/number { season, episode }. Pre-filled with
// the episode's season and number (empty when it has none). Both are whole
// numbers: season 0 or more (0 = specials), episode 1 or more, checked here
// first. The answer names the series that now holds the episode: another one
// when the file belongs to the series of its folder.
// Mount it while it should be open (it reads `episode` once).
import { createSignal, createUniqueId } from "solid-js";
import { api } from "../api/client";
import type { EpisodeNumberResult, TitleEpisode } from "../api/types";
import Button from "../components/Button";
import Dialog from "../components/Dialog";
import ErrorText from "../components/ErrorText";
import Field from "../components/Field";
import { createAction } from "../forms";
import { errorText, t } from "../i18n";
import { mainFile } from "../titleFormat";

/** "S01E02". */
export function episodeCode(season: number, episode: number): string {
  const pad = (n: number) => String(n).padStart(2, "0");
  return `S${pad(season)}E${pad(episode)}`;
}

/** A whole number of at least min, or undefined. */
function wholeNumber(text: string, min: number): number | undefined {
  const s = text.trim();
  if (!/^\d+$/.test(s)) return undefined;
  const n = Number(s);
  return Number.isSafeInteger(n) && n >= min ? n : undefined;
}

export interface EpisodeNumberDialogProps {
  episode: TitleEpisode;
  /** The season the episode is in now. */
  season: number;
  onClose(): void;
  /** Saved: the series that now holds the episode, and the number it got. */
  onSaved(result: EpisodeNumberResult, season: number, episode: number): void;
}

export default function EpisodeNumberDialog(props: EpisodeNumberDialogProps) {
  const ep = props.episode;
  const [season, setSeason] = createSignal(String(props.season));
  const [episode, setEpisode] = createSignal(ep.episode === null ? "" : String(ep.episode));
  const [seasonError, setSeasonError] = createSignal<string>();
  const [episodeError, setEpisodeError] = createSignal<string>();
  const formId = createUniqueId();
  const path = mainFile(ep.files)?.path;

  const save = createAction((body: { season: number; episode: number }) =>
    api<EpisodeNumberResult>("PUT", `/episodes/${ep.id}/number`, body),
  );

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    const s = wholeNumber(season(), 0);
    const n = wholeNumber(episode(), 1);
    setSeasonError(s === undefined ? t("episodeNumber.seasonInvalid") : undefined);
    setEpisodeError(n === undefined ? t("episodeNumber.episodeInvalid") : undefined);
    if (s === undefined || n === undefined) return;
    const r = await save.run({ season: s, episode: n });
    if (r) {
      props.onSaved(r, s, n);
      props.onClose();
    }
  }

  return (
    <Dialog
      open
      title={t("episodeNumber.title")}
      onClose={() => props.onClose()}
      footer={
        <>
          <Button variant="secondary" onClick={() => props.onClose()}>
            {t("common.cancel")}
          </Button>
          <Button variant="primary" type="submit" form={formId} busy={save.pending()}>
            {t("common.save")}
          </Button>
        </>
      }
    >
      <form id={formId} class="form" onSubmit={(e) => void submit(e)} novalidate>
        {path && <code class="title-head-path">{path}</code>}
        <div class="form-row">
          <Field
            label={t("episodeNumber.season")}
            value={season()}
            inputmode="numeric"
            maxlength={4}
            error={seasonError()}
            onInput={(e) => {
              setSeason(e.currentTarget.value);
              setSeasonError(undefined);
            }}
          />
          <Field
            data-autofocus
            label={t("episodeNumber.episode")}
            value={episode()}
            inputmode="numeric"
            maxlength={4}
            error={episodeError()}
            onInput={(e) => {
              setEpisode(e.currentTarget.value);
              setEpisodeError(undefined);
            }}
          />
        </div>
        <ErrorText>{save.error() ? errorText(save.error()!) : undefined}</ErrorText>
      </form>
    </Dialog>
  );
}
