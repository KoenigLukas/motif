import { useRef, type ComponentProps, type ReactNode } from 'react';
import { Dialog, Heading, Modal, ModalOverlay } from 'react-aria-components';
import { useIntl } from 'react-intl';
import { useKeyboardRoom } from '../hooks/useKeyboardRoom';
import { CloseIcon } from '../icons';
import { joinClasses } from './classNames';
import { IconButton } from './IconButton';
import { MessagePlaceProvider } from './Message';
import styles from './Overlay.module.css';

export interface DialogSurfaceProps {
  isOpen: boolean;
  onOpenChange?: (isOpen: boolean) => void;
  isDismissable?: boolean;
  isKeyboardDismissDisabled?: boolean;
  /** `dialog` (default): a sheet from the bottom edge on phones, as high as its content. `sheet`: full height minus a top gap on phones. Both are centered from 768 px. */
  variant?: 'dialog' | 'sheet';
  role?: 'dialog' | 'alertdialog';
  'aria-label'?: string;
  'aria-describedby'?: string;
  /** Class for the RAC Dialog (the padded content frame). */
  className?: string;
  /** Class added to the glass surface, for example a fixed size. */
  surfaceClassName?: string;
  /** Passed to the Dialog: `{({ close }) => ...}` works as in React Aria. */
  children: ComponentProps<typeof Dialog>['children'];
}

/**
 * The one glass surface of every page dialog and sheet: scrim, glass fill with its solid twin,
 * sheet-up and exit motion. `DialogHead` and `DialogFoot` are its first and last part. Wraps RAC
 * `ModalOverlay` + `Modal` + `Dialog`; focus handling stays with React Aria. While the keyboard of a phone is
 * open, the surface stands above it (`useKeyboardRoom`).
 */
export function DialogSurface({
  isOpen,
  onOpenChange,
  isDismissable,
  isKeyboardDismissDisabled,
  variant = 'dialog',
  role,
  'aria-label': ariaLabel,
  'aria-describedby': ariaDescribedBy,
  className,
  surfaceClassName,
  children,
}: DialogSurfaceProps) {
  const overlayRef = useRef<HTMLDivElement>(null);
  useKeyboardRoom(overlayRef, isOpen);
  return (
    <ModalOverlay
      ref={overlayRef}
      isOpen={isOpen}
      onOpenChange={onOpenChange}
      isDismissable={isDismissable}
      isKeyboardDismissDisabled={isKeyboardDismissDisabled}
      className={styles.overlay}
    >
      <Modal className={joinClasses(styles.modal, variant === 'sheet' && styles.sheet, surfaceClassName)}>
        {/* The dialog covers the row of messages, so it says itself what fails in it. */}
        <MessagePlaceProvider value="place">
          <Dialog
            role={role}
            aria-label={ariaLabel}
            aria-describedby={ariaDescribedBy}
            className={joinClasses(styles.dialog, className)}
          >
            {children}
          </Dialog>
        </MessagePlaceProvider>
      </Modal>
    </ModalOverlay>
  );
}

export interface DialogHeadProps {
  readonly title: ReactNode;
  /** Draws the round X at the end. Leave it out where another button is already named "Close". */
  readonly onClose?: (() => void) | undefined;
  readonly isCloseDisabled?: boolean;
}

/** The title of a dialog (it names the dialog) and the round X. */
export function DialogHead({ title, onClose, isCloseDisabled = false }: DialogHeadProps) {
  const intl = useIntl();
  return (
    <div className={styles.head}>
      <Heading slot="title" level={2} className={styles.title}>
        {title}
      </Heading>
      {onClose ? (
        <IconButton
          type="button"
          variant="quiet"
          tooltip=""
          aria-label={intl.formatMessage({ id: 'common.action.close' })}
          onPress={onClose}
          isDisabled={isCloseDisabled}
          className={styles.close}
        >
          <CloseIcon size="sm" />
        </IconButton>
      ) : null}
    </div>
  );
}

export interface DialogFootProps {
  /** Stands at the start, apart from the others: the way to delete the thing the dialog edits. */
  readonly leading?: ReactNode;
  /** The buttons that end the dialog, the main one last. */
  readonly children: ReactNode;
}

/** The buttons of a dialog or form: at the end, on a phone as wide as the sheet. */
export function DialogFoot({ leading, children }: DialogFootProps) {
  return (
    <div className={styles.foot}>
      {leading ? <div className={styles.leading}>{leading}</div> : null}
      {children}
    </div>
  );
}
