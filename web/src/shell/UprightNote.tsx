import { useCallback, useLayoutEffect, useRef, useState, useSyncExternalStore } from 'react';
import { useIntl } from 'react-intl';
import { Button } from '../components';
import { matchesMedia } from '../hooks/useMediaQuery';
import { PhoneIcon } from '../icons';
import styles from './UprightNote.module.css';

/** The shorter side of a screen from which it is a tablet, in CSS pixels: where Android draws the line too. */
const TABLET_FROM = 600;

/** Undefined in JSDOM. */
const screenOrientation = () => (window.screen as { readonly orientation?: ScreenOrientation }).orientation;

/**
 * Whether this is a phone held sideways. The screen decides, not the window: a small window of a computer is no
 * phone, and a keyboard that makes the window of an upright phone wider than high does not turn it.
 */
function isPhoneSideways(): boolean {
  return (
    matchesMedia('(pointer: coarse) and (orientation: landscape)') &&
    Math.min(window.screen.width, window.screen.height) < TABLET_FROM &&
    screenOrientation()?.type.startsWith('landscape') === true
  );
}

function subscribeToTurns(onChange: () => void): () => void {
  window.addEventListener('resize', onChange);
  // The window has its new size before or after this event, depending on the browser.
  const orientation = screenOrientation();
  orientation?.addEventListener('change', onChange);
  return () => {
    window.removeEventListener('resize', onChange);
    orientation?.removeEventListener('change', onChange);
  };
}

/**
 * Asks to turn a phone upright (D-283): a page cannot stop the rotation in Safari, nor in a tab of Chrome. The page
 * below stays as it is and its music plays on. Who cannot turn the phone goes on sideways (WCAG 1.3.4), until the
 * page is loaded again.
 */
export function UprightNote() {
  const [isDismissed, setIsDismissed] = useState(false);
  const isSideways = useSyncExternalStore(subscribeToTurns, isPhoneSideways, () => false);
  const dismiss = useCallback(() => setIsDismissed(true), []);
  return isSideways && !isDismissed ? <Note onDismiss={dismiss} /> : null;
}

function Note({ onDismiss }: { readonly onDismiss: () => void }) {
  const intl = useIntl();
  const ref = useRef<HTMLDialogElement>(null);
  const titleRef = useRef<HTMLHeadingElement>(null);
  // The browser's own dialog: it lies above an open sheet or menu of the page and gives the focus back.
  useLayoutEffect(() => {
    const dialog = ref.current;
    dialog?.showModal();
    // Not the button: the ring around it would make it the thing to do.
    titleRef.current?.focus();
    return () => dialog?.close();
  }, []);
  return (
    <dialog ref={ref} className={styles.note} aria-labelledby="upright-title" aria-describedby="upright-body" onCancel={onDismiss}>
      <PhoneIcon size="lg" className={styles.phone} />
      <h2 ref={titleRef} id="upright-title" tabIndex={-1} className={styles.title}>
        {intl.formatMessage({ id: 'shell.upright.title' })}
      </h2>
      <p id="upright-body" className={styles.body}>
        {intl.formatMessage({ id: 'shell.upright.body' })}
      </p>
      <Button variant="quiet" onPress={onDismiss}>
        {intl.formatMessage({ id: 'shell.upright.anyway' })}
      </Button>
    </dialog>
  );
}
