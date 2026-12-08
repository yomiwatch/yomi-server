// What the views of the media page (grid and table) share.
import type { BrowseItem, ItemKind } from "../api/types";
import { t } from "../i18n";
import type { MenuItem } from "./MenuButton";

/** The file name of a path ("/media/films/a.mkv" gives "a.mkv"). */
export function fileName(path: string): string {
  return path.split(/[\\/]/).filter(Boolean).pop() ?? path;
}

/**
 * The options menu of a title: Edit title, Scan title and Scan library.
 * Without `onEdit` (the detail page, whose hero has an Edit title button)
 * no Edit title.
 */
export function titleMenuItems(actions: { onEdit?: () => void; onScanTitle: () => void; onScan: () => void }): MenuItem[] {
  const items: MenuItem[] = [];
  if (actions.onEdit) items.push({ label: t("media.editTitle"), onSelect: actions.onEdit });
  items.push({ label: t("media.scanTitle"), onSelect: actions.onScanTitle });
  items.push({ label: t("media.scanLibrary"), onSelect: actions.onScan });
  return items;
}

/** What a view of the titles (grid or list) gets from the page shell. */
export type MediaViewProps = {
  kind: ItemKind;
  items: BrowseItem[];
  /** The wanted subtitle languages in the configured order (empty while subtitles are off). */
  languages?: string[];
  /** The first page is being reloaded. */
  busy?: boolean;
  onEdit(item: BrowseItem): void;
  onScanTitle(item: BrowseItem): void;
  onScan(item: BrowseItem): void;
};
