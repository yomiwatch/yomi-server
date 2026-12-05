// What the views of the media page (grid and table) share.
import type { BrowseItem, ItemKind } from "../api/types";
import { t } from "../i18n";
import type { MenuItem } from "./MenuButton";

/** The options menu of a title: the actions a grid tile, a table row and the detail page share. */
export function titleMenuItems(actions: { onEdit: () => void; onScan: () => void }): MenuItem[] {
  return [
    { label: t("media.editTitle"), onSelect: actions.onEdit },
    { label: t("media.scanLibrary"), onSelect: actions.onScan },
  ];
}

/** What a view of the titles (grid or list) gets from the page shell. */
export type MediaViewProps = {
  kind: ItemKind;
  items: BrowseItem[];
  /** The first page is being reloaded. */
  busy?: boolean;
  onEdit(item: BrowseItem): void;
  onScan(item: BrowseItem): void;
};
