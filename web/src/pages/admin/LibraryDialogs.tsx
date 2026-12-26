import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useIntl } from 'react-intl';
import { useToast } from '../../components';
import { AdminLibrariesPage, type LibraryActionHandlers, type LibraryListApi } from './AdminLibrariesPage';
import { LibraryActionDialog, type LibraryAction } from './LibraryActionDialog';
import { LibraryFormDialog } from './LibraryFormDialog';
import { LibraryPreviewDialog } from './LibraryPreviewDialog';
import { libraryToast } from './libraryText';
import type { Library } from '../../api';

type OpenDialog =
  | { readonly kind: 'create' }
  | { readonly kind: 'edit'; readonly library: Library }
  | { readonly kind: 'preview'; readonly library: Library }
  | { readonly kind: LibraryAction; readonly library: Library };

/**
 * Moves focus to the named element once the dialog is gone. The dialog's own focus restore (React
 * Aria returns focus to the trigger, or to the next tabbable element when the trigger no longer
 * exists) runs a frame or two after the unmount, so a single focus() can lose the race. Keep
 * claiming focus for a short window of frames until the dialog has left the DOM and the element
 * has held focus for a few frames in a row (at most 60 frames). Returns a function that stops it,
 * so the loop cannot take focus on the page that comes next (BUG-075).
 */
function focusAfterClose(find: () => HTMLElement | null): () => void {
  let frames = 0;
  let held = 0;
  let frame = 0;
  const tick = () => {
    frames += 1;
    const dialogGone = document.querySelector('[role="dialog"], [role="alertdialog"]') === null;
    const element = find();
    if (element && dialogGone) {
      if (document.activeElement === element) {
        held += 1;
      } else {
        held = 0;
        element.focus();
      }
    }
    if (held < 4 && frames < 60) {
      frame = window.requestAnimationFrame(tick);
    }
  };
  frame = window.requestAnimationFrame(tick);
  return () => window.cancelAnimationFrame(frame);
}

/** The row's "More actions" button (the row menu's trigger): where focus returns from its dialogs. */
function menuButtonOf(libraryId: string): HTMLElement | null {
  return rowOf(libraryId)?.querySelector<HTMLElement>('button[data-library-actions]') ?? null;
}

/** The library's row: the list item around its name, which carries the id. */
function rowOf(libraryId: string): HTMLElement | null {
  return document.querySelector<HTMLElement>(`[data-library-id="${libraryId}"]`)?.closest('li') ?? null;
}

/**
 * /admin/libraries with its dialogs (CD6 library-edit, browse-library BL-14): Create, Edit, Publish,
 * Unpublish, Delete and the Browse files preview, wired through the seam of AdminLibrariesPage
 * (C6.5). Nothing changes in the list before the server confirms (FR-APP-006): a success
 * puts the returned library in the list, a failure leaves the list as it was.
 */
export function LibrariesAdminPage() {
  const { addToast } = useToast();
  const intl = useIntl();
  const [dialog, setDialog] = useState<OpenDialog | null>(null);
  const close = useCallback(() => setDialog(null), []);
  /** The running focus loops; they stop when the page unmounts. */
  const focusLoops = useRef(new Set<() => void>());
  useEffect(() => {
    const loops = focusLoops.current;
    return () => {
      loops.forEach((stop) => stop());
      loops.clear();
    };
  }, []);
  const focusWhenClosed = useCallback((find: () => HTMLElement | null) => {
    focusLoops.current.add(focusAfterClose(find));
  }, []);
  /** Closes a dialog opened from a row menu; focus returns to that row's "More actions" button. */
  const closeToRow = useCallback((libraryId: string) => {
    setDialog(null);
    focusWhenClosed(() => menuButtonOf(libraryId));
  }, [focusWhenClosed]);

  const actions = useMemo<LibraryActionHandlers>(
    () => ({
      onCreate: () => setDialog({ kind: 'create' }),
      onEdit: (library) => setDialog({ kind: 'edit', library }),
      onBrowse: (library) => setDialog({ kind: 'preview', library }),
      onPublish: (library) => setDialog({ kind: 'publish', library }),
      onUnpublish: (library) => setDialog({ kind: 'unpublish', library }),
      onDelete: (library) => setDialog({ kind: 'delete', library }),
    }),
    [],
  );

  const renderDialogs = (list: LibraryListApi) => {
    if (!dialog) {
      return null;
    }
    const reload = () => void list.refresh();
    const stillListed = (library: Library) => list.libraries.some((entry) => entry.id === library.id);
    if (dialog.kind === 'create') {
      return (
        <LibraryFormDialog
          mode={{ kind: 'create' }}
          libraries={list.libraries}
          onClose={close}
          onReload={reload}
          onSaved={(library, toast) => {
            list.add(library);
            addToast({ variant: 'success', title: toast });
            close();
            focusWhenClosed(() => rowOf(library.id)?.querySelector<HTMLElement>('[data-focus-target]') ?? null);
            reload();
          }}
        />
      );
    }
    if (dialog.kind === 'edit') {
      const opened = dialog.library;
      return (
        <LibraryFormDialog
          key={opened.id}
          mode={{
            kind: 'edit',
            library: opened,
            current: list.libraries.find((entry) => entry.id === opened.id),
          }}
          libraries={list.libraries}
          onClose={() => closeToRow(opened.id)}
          onReload={reload}
          onSaved={(library, toast) => {
            list.replace(library);
            addToast({ variant: 'success', title: toast });
            closeToRow(library.id);
          }}
        />
      );
    }
    if (dialog.kind === 'preview') {
      return <LibraryPreviewDialog
          key={dialog.library.id}
          library={dialog.library}
          onClose={() => closeToRow(dialog.library.id)}
        />;
    }
    const { library } = dialog;
    const action = dialog.kind;
    return (
      <LibraryActionDialog
        key={`${action}-${library.id}`}
        action={action}
        library={library}
        isGone={!stillListed(library)}
        onClose={() => closeToRow(library.id)}
        onReload={reload}
        onDone={(saved) => {
          close();
          if (action === 'delete') {
            list.remove(library.id);
            addToast({ variant: 'success', title: libraryToast(intl, 'deleted', library.name) });
            focusWhenClosed(() => {
              const heading = document.querySelector<HTMLElement>('h1');
              heading?.setAttribute('tabindex', '-1');
              return heading;
            });
            reload();
            return;
          }
          if (!saved) {
            return;
          }
          list.replace(saved);
          addToast({
            variant: 'success',
            title: libraryToast(intl, action === 'publish' ? 'published' : 'unpublished', saved.name),
          });
          focusWhenClosed(() => menuButtonOf(saved.id));
        }}
      />
    );
  };

  return <AdminLibrariesPage actions={actions} renderDialogs={renderDialogs} />;
}
