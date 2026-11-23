// "Add library" / "Edit library" on the Libraries page (canvas
// "BeheerBibliothekenToevoegen"): the LibraryForm in a dialog. It adds the
// library (or changes `existing`) and starts its scan.
import type { Library } from "../api/types";
import Dialog from "../components/Dialog";
import LibraryForm from "../components/LibraryForm";
import { t } from "../i18n";

export interface AddLibraryDialogProps {
  open: boolean;
  /** The library to change; without it a new one is added. */
  existing?: Library;
  onClose(): void;
  /** The library was saved (also when its scan then failed to start). */
  onSaved(library: Library): void;
  /** The library was saved and its scan started; the dialog should close. */
  onDone(library: Library): void;
}

export default function AddLibraryDialog(props: AddLibraryDialogProps) {
  return (
    <Dialog
      open={props.open}
      title={props.existing ? t("libraries.editTitle") : t("libraries.add")}
      class="dialog-wide"
      onClose={() => props.onClose()}
    >
      <LibraryForm existing={props.existing} onSaved={(l) => props.onSaved(l)} onDone={(l) => props.onDone(l)} />
    </Dialog>
  );
}
