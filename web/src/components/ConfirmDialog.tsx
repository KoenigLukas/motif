import { useEffect, useId, useLayoutEffect, useRef, type FormEvent, type ReactNode, type RefObject } from 'react';
import { useIntl } from 'react-intl';
import { Alert } from './Alert';
import { Button } from './Button';
import { DialogFoot, DialogHead, DialogSurface } from './DialogSurface';
import { FormAlert } from './FormAlert';
import styles from './ConfirmDialog.module.css';

export interface ConfirmDialogError {
  message: string;
  /** Collapsed Details text, for example "Code: wrong_password". */
  details?: string;
}

export interface ConfirmDialogProps {
  isOpen: boolean;
  title: string;
  /** Consequence text. Linked as the dialog description. */
  description: ReactNode;
  /** Label of the confirm button, for example "Delete my account". */
  confirmLabel: string;
  cancelLabel?: string;
  /** Destructive (default) or primary confirm button. */
  confirmVariant?: 'destructive' | 'primary';
  /** True while the server call runs: confirm shows a spinner, Cancel and Escape do nothing (FR-APP-006). */
  isConfirming?: boolean;
  /** Inline error from the server; the dialog stays open so the user keeps context (A14). */
  error?: ConfirmDialogError | null;
  /**
   * The action is no longer allowed (item deleted, right removed; live-updates P2, P6): the dialog
   * stays mounted with its fields and focus, the confirm button is replaced by this inline alert,
   * and Cancel stays (set cancelLabel to "Close").
   */
  blockedAlert?: { title: string; body?: string } | null;
  /** The action is not possible in this state (for example a room that plays): the confirm button stays, disabled; Enter does nothing. */
  isConfirmDisabled?: boolean;
  /** Id of an element that explains why the confirm button is disabled (aria-describedby). */
  confirmDescribedBy?: string;
  /** Called on confirm (button or Enter inside the extra content). */
  onConfirm: () => void;
  /** Called on Cancel and on Escape. */
  onCancel: () => void;
  /**
   * Form dialogs: the element that gets the initial focus instead of Cancel (for example the
   * first field). Default: Cancel is focused first.
   */
  initialFocusRef?: RefObject<HTMLElement | null>;
  /** At the start of the foot, apart from the others, for example "Delete room" in the dialog that edits it. */
  leading?: ReactNode;
  /** Extra content between the description and the buttons, for example a password field. */
  children?: ReactNode;
}

/**
 * Confirmation modal (role="alertdialog"). Cancel is focused first; the X does the same as
 * Cancel. A centered dialog from 768 px and a bottom sheet on phones (ia.md section 5).
 */
export function ConfirmDialog({
  isOpen,
  title,
  description,
  confirmLabel,
  cancelLabel,
  confirmVariant = 'destructive',
  isConfirming = false,
  error,
  blockedAlert = null,
  isConfirmDisabled = false,
  confirmDescribedBy,
  onConfirm,
  onCancel,
  initialFocusRef,
  leading,
  children,
}: ConfirmDialogProps) {
  const intl = useIntl();
  const closeLabel = intl.formatMessage({ id: 'common.action.close' });
  const descriptionId = useId();
  const cancelRef = useRef<HTMLButtonElement>(null);
  const confirmHadFocus = useRef(false);

  // Form dialogs may name another element for the initial focus (default: Cancel, below).
  useEffect(() => {
    if (isOpen && initialFocusRef) {
      initialFocusRef.current?.focus();
    }
  }, [isOpen, initialFocusRef]);

  // N6: blockedAlert removes the confirm button and the X; if one had focus, focus goes to Cancel/Close.
  const isBlocked = blockedAlert !== null;
  useLayoutEffect(() => {
    if (isBlocked && (confirmHadFocus.current || document.activeElement === document.body)) {
      confirmHadFocus.current = false;
      cancelRef.current?.focus();
    }
  }, [isBlocked]);

  function handleSubmit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!isConfirming && !blockedAlert && !isConfirmDisabled) {
      onConfirm();
    }
  }

  return (
    <DialogSurface
      isOpen={isOpen}
      isDismissable={false}
      isKeyboardDismissDisabled={isConfirming}
      onOpenChange={(open) => {
        if (!open && !isConfirming) {
          onCancel();
        }
      }}
      role="alertdialog"
      aria-describedby={descriptionId}
    >
      {/* Where the button in the foot is the "Close" already, there is no second one. */}
      <DialogHead title={title} onClose={isBlocked || cancelLabel === closeLabel ? undefined : onCancel} isCloseDisabled={isConfirming} />
      <div id={descriptionId} className={styles.description}>
        {description}
      </div>
      {error ? <FormAlert count={1} body={error.message} details={error.details} /> : null}
      <form className={styles.form} onSubmit={handleSubmit} noValidate>
        {children}
        {blockedAlert ? (
          <Alert variant="danger" title={blockedAlert.title} body={blockedAlert.body} />
        ) : null}
        <DialogFoot leading={leading}>
          {/* eslint-disable-next-line jsx-a11y/no-autofocus -- alertdialog focus order requires Cancel first (A2) */}
          <Button ref={cancelRef} autoFocus={!initialFocusRef} type="button" variant="secondary" onPress={onCancel} isDisabled={isConfirming}>
            {cancelLabel ?? intl.formatMessage({ id: 'common.action.cancel' })}
          </Button>
          {blockedAlert ? null : (
            <Button
              type="submit"
              variant={confirmVariant}
              isPending={isConfirming}
              isDisabled={isConfirmDisabled}
              aria-describedby={confirmDescribedBy}
              onFocusChange={(focused) => {
                confirmHadFocus.current = focused;
              }}
            >
              {confirmLabel}
            </Button>
          )}
        </DialogFoot>
      </form>
    </DialogSurface>
  );
}
