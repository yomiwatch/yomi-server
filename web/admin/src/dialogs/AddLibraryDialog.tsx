// "Add library" / "Edit library" on the Libraries page (canvas
// "BeheerBibliothekenToevoegen"): the LibraryForm in a dialog. It adds the
// library (or changes `existing`) and starts its scan. Closing it with
// unsaved input asks first. A new library asks which households see it (all
// checked), when there is more than one.
import { createSignal, onMount } from "solid-js";
import type { Household, Library } from "../api/types";
import Dialog from "../components/Dialog";
import { createDiscardGuard } from "../components/DiscardGuard";
import LibraryForm from "../components/LibraryForm";
import { t } from "../i18n";
import { fetchQuery } from "../queries";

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
  let formDirty = () => false;
  // Optional: without the households the choice isn't offered (all see it).
  const [households, setHouseholds] = createSignal<Household[]>();
  onMount(() => {
    if (!props.existing) fetchQuery<Household[]>("/households").then((h) => setHouseholds(h.length > 1 ? h : undefined), () => {});
  });
  const guard = createDiscardGuard(
    () => props.open && formDirty(),
    () => props.onClose(),
  );
  return (
    <Dialog
      open={props.open}
      title={props.existing ? t("libraries.editTitle") : t("libraries.add")}
      class="dialog-wide"
      onClose={guard.close}
    >
      <LibraryForm
        existing={props.existing}
        households={households()}
        onSaved={(l) => props.onSaved(l)}
        onDone={(l) => props.onDone(l)}
        dirtyRef={(d) => (formDirty = d)}
      />
      {guard.confirm}
    </Dialog>
  );
}
