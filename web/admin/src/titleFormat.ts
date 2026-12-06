// Display text for the files of a title: sizes, resolution, durations, tracks.
import type { AudioTrack, SubtitleTrack, TitleFile } from "./api/types";
import { lang, t } from "./i18n";

/** ISO 639-2 codes (ffprobe's) with a two-letter form, plus the bibliographic variants. */
const twoLetter: Record<string, string> = {
  eng: "en", nld: "nl", dut: "nl", deu: "de", ger: "de", fra: "fr", fre: "fr", spa: "es", ita: "it", por: "pt",
  jpn: "ja", zho: "zh", chi: "zh", kor: "ko", rus: "ru", swe: "sv", nor: "no", dan: "da", fin: "fi", pol: "pl",
  tur: "tr", ara: "ar", heb: "he", hin: "hi", ces: "cs", cze: "cs", hun: "hu", ell: "el", gre: "el", ukr: "uk",
};

function shortCode(code: string): string {
  const c = code.toLowerCase();
  return twoLetter[c] ?? c;
}

/** "English" for "eng" / "en", in the UI language; the code itself when unknown. */
export function languageName(code: string | undefined): string {
  if (!code || code === "und") return t("title.unknownLanguage");
  const c = shortCode(code);
  try {
    return new Intl.DisplayNames([lang()], { type: "language" }).of(c) ?? code;
  } catch {
    return code;
  }
}

/** "EN" for "eng" / "en". */
export function languageShort(code: string): string {
  return shortCode(code).toUpperCase();
}

/** "4.2 GB", "850 MB". */
export function formatSize(bytes: number): string {
  const units = ["B", "KB", "MB", "GB", "TB"];
  let v = bytes;
  let i = 0;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${i === 0 || v >= 100 ? Math.round(v) : v.toFixed(1)} ${units[i]}`;
}

const hdrNames: Record<string, string> = { hdr10: "HDR10", hlg: "HLG", dv: "Dolby Vision", "dv-hdr10": "Dolby Vision" };

/** "HDR10" for the server's "hdr10"; unknown values in uppercase. */
export function hdrName(hdr: string): string {
  return hdrNames[hdr.toLowerCase()] ?? hdr.toUpperCase();
}

/** "2160p HDR10"; "" without video. */
export function formatResolution(video: TitleFile["video"]): string {
  if (!video) return "";
  const p = video.height > 0 ? `${video.height}p` : `${video.width}w`;
  return video.hdr ? `${p} ${hdrName(video.hdr)}` : p;
}

/** "1h 52m", "42m". */
export function formatDuration(seconds: number): string {
  const m = Math.round(seconds / 60);
  return m >= 60 ? `${Math.floor(m / 60)}h ${m % 60}m` : `${m}m`;
}

const codecNames: Record<string, string> = {
  eac3: "E-AC-3", ac3: "AC-3", dts: "DTS", truehd: "TrueHD", aac: "AAC", flac: "FLAC", opus: "Opus", mp3: "MP3", vorbis: "Vorbis",
  subrip: "SRT", srt: "SRT", ass: "ASS", ssa: "SSA", webvtt: "WebVTT", mov_text: "TX3G",
  hdmv_pgs_subtitle: "PGS", pgs: "PGS", dvd_subtitle: "VobSub", dvdsub: "VobSub",
};

function codec(c: string): string {
  return codecNames[c.toLowerCase()] ?? c.toUpperCase();
}

function channels(n: number): string {
  return n > 2 ? `${n - 1}.1` : `${n}.0`;
}

/** "E-AC-3 5.1". */
export function audioDetail(a: AudioTrack): string {
  return `${codec(a.codec)} ${channels(a.channels)}`;
}

/** "English · E-AC-3 5.1". */
export function audioText(a: AudioTrack): string {
  return `${languageName(a.language)} · ${audioDetail(a)}`;
}

/** "PGS (image)", "SRT · forced". */
export function subtitleDetail(s: SubtitleTrack): string {
  let text = codec(s.codec);
  if (s.image) text += ` (${t("title.subtitleImage")})`;
  if (s.forced) text += ` · ${t("title.forced")}`;
  return text;
}

/** "Dutch · PGS (image)", "English · SRT · forced". */
export function subtitleText(s: SubtitleTrack): string {
  return `${languageName(s.language)} · ${subtitleDetail(s)}`;
}

const videoCodecNames: Record<string, string> = { h264: "H.264", hevc: "HEVC", h265: "HEVC", av1: "AV1", vp9: "VP9", mpeg4: "MPEG-4", mpeg2video: "MPEG-2", vc1: "VC-1" };

/** "HEVC" for ffprobe's "hevc"; "" without a codec. */
export function videoCodecName(c: string): string {
  return videoCodecNames[c.toLowerCase()] ?? c.toUpperCase();
}

/** "3840 × 2160 · HDR10"; "" without video. */
export function formatPicture(video: TitleFile["video"]): string {
  if (!video) return "";
  const size = `${video.width} × ${video.height}`;
  return video.hdr ? `${size} · ${hdrName(video.hdr)}` : size;
}

/** The file an episode or title plays: the playable one, else the first. */
export function mainFile(files: TitleFile[]): TitleFile | undefined {
  return files.find((f) => f.playable) ?? files[0];
}
