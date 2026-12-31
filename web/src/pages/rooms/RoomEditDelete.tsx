import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react';
import { useIntl } from 'react-intl';
import type { EntitySymbol } from '../../api';
import { Button, ConfirmDialog } from '../../components';
import { mainHeading, scheduleFocusAfterRestore } from '../../hooks/useFocusHelpers';

interface PlaceDraft {
  readonly name: string;
  readonly description: string;
  readonly symbol?: EntitySymbol | null;
  /** Of a room. */
  readonly floorId?: string | null;
}

export interface DeleteInEditOptions {
  readonly isOpen: boolean;
  /** "Delete room"; the same words as in the confirmation. */
  readonly label: string;
  /** What the dialog shows for the item now. */
  readonly initial: PlaceDraft;
  readonly draft: PlaceDraft;
  /** The dialog saves, or its item or the right is gone: there is nothing to delete. */
  readonly isHidden: boolean;
  /** Closes the dialog and opens the confirmation. */
  readonly onDelete: () => void;
}

/**
 * Delete at the start of the foot of a room's or speaker group's edit dialog (FEAT-163). It opens the
 * confirmation; typed changes that would be lost are asked about first.
 */
export function useDeleteInEdit({ isOpen, label, initial, draft, isHidden, onDelete }: DeleteInEditOptions): {
  readonly leading: ReactNode;
  readonly question: ReactNode;
} {
  const intl = useIntl();
  // As the form does: a change counts against the values the dialog opened with.
  const [opened, setOpened] = useState(initial);
  const [wasOpen, setWasOpen] = useState(isOpen);
  const [isAsking, setIsAsking] = useState(false);
  if (isOpen !== wasOpen) {
    setWasOpen(isOpen);
    setIsAsking(false);
    if (isOpen) setOpened(initial);
  }
  const isDirty =
    draft.name.trim() !== opened.name ||
    draft.description.trim() !== opened.description ||
    (draft.symbol ?? null) !== (opened.symbol ?? null) ||
    (draft.floorId ?? null) !== (opened.floorId ?? null);
  return {
    leading: isHidden ? null : (
      <Button type="button" variant="destructiveQuiet" onPress={() => (isDirty ? setIsAsking(true) : onDelete())}>
        {label}
      </Button>
    ),
    question: (
      // It opens from inside the form: its own submit must not save the drafts it asks about.
      <div onSubmit={(event) => event.stopPropagation()}>
        <ConfirmDialog
          isOpen={isAsking && !isHidden}
          title={intl.formatMessage({ id: 'components.leaveGuard.title' })}
          description={intl.formatMessage({ id: 'rooms.edit.unsaved' }, { name: opened.name })}
          confirmLabel={intl.formatMessage({ id: 'components.leaveGuard.leave' })}
          cancelLabel={intl.formatMessage({ id: 'components.leaveGuard.stay' })}
          onConfirm={() => {
            setIsAsking(false);
            onDelete();
          }}
          onCancel={() => setIsAsking(false)}
        />
      </div>
    ),
  };
}

/**
 * For a dialog that leaves with its page: while it is there the next page cannot take the focus, and then
 * the dialog would hand it back to a button that is gone. Call the result before the navigation; the
 * heading of the next page has the focus once the dialog has left.
 */
export function useFocusOnNextPage(): () => void {
  const isLeaving = useRef(false);
  useEffect(
    () => () => {
      if (isLeaving.current) scheduleFocusAfterRestore(mainHeading);
    },
    [],
  );
  return useCallback(() => {
    isLeaving.current = true;
  }, []);
}
