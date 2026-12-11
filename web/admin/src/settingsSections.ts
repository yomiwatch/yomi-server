// The settings pages, in navigation order (/admin/settings/<section>).
export type SettingsSection = "general" | "providers" | "metadata" | "subtitles" | "segments" | "transcoding" | "network";
export const settingsSections: SettingsSection[] = ["general", "providers", "metadata", "subtitles", "segments", "transcoding", "network"];
