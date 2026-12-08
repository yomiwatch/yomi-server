// The settings pages, in navigation order (/admin/settings/<section>).
export type SettingsSection = "general" | "metadata" | "subtitles" | "transcoding" | "network";
export const settingsSections: SettingsSection[] = ["general", "metadata", "subtitles", "transcoding", "network"];
