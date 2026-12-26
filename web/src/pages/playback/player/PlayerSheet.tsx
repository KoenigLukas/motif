import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from 'react';
import { createPortal } from 'react-dom';
import { useIntl } from 'react-intl';
import { Button } from 'react-aria-components';
import { litProps, type Light } from '../../../theme';
import { usePullDown } from './usePullDown';
import vhStyles from '../../../components/visuallyHidden.module.css';
import styles from './PlayerSheet.module.css';

/** A little longer than the sheet's way out (`--motif-duration-normal`). */
const WAY_OUT_MS = 260;

interface PlayerSheetProps {
  readonly isOpen: boolean;
  readonly label: string;
  readonly light: Light | null;
  /** The page's own live region is out of reach while the sheet is open. */
  readonly announcement: string;
  readonly onClose: () => void;
  readonly children: ReactNode;
}

/** Everything beside the sheet is out of reach; what opens later (a menu of the sheet) is not. */
function hideTheRest(overlay: HTMLElement): () => void {
  const hidden = [...document.body.children].filter(
    (element) =>
      element !== overlay &&
      !element.hasAttribute('inert') &&
      !element.matches('script, style, [data-live-announcer], [data-react-aria-top-layer]'),
  );
  const own = hidden.filter((element) => !element.hasAttribute('aria-hidden'));
  hidden.forEach((element) => element.setAttribute('inert', ''));
  own.forEach((element) => element.setAttribute('aria-hidden', 'true'));
  return () => {
    hidden.forEach((element) => element.removeAttribute('inert'));
    own.forEach((element) => element.removeAttribute('aria-hidden'));
  };
}

/**
 * A sheet of the phone player over the page: at most three quarters high, its content scrolls below the
 * grip. The grip is the Close button; pulling it down, Escape and a tap beside the sheet close it too.
 *
 * No `DialogSurface`: the content belongs to the page and only moves in here, so that a request outlives a
 * closed sheet. The focus trap of a React Aria modal knows its own React children alone and takes the focus
 * back from the menus of such content. Here `inert` on the rest keeps the focus in.
 */
export function PlayerSheet(props: PlayerSheetProps) {
  const [isShown, setShown] = useState(props.isOpen);
  if (props.isOpen && !isShown) setShown(true);
  return isShown ? createPortal(<OpenSheet {...props} onGone={() => setShown(false)} />, document.body) : null;
}

function OpenSheet({
  isOpen,
  label,
  light,
  announcement,
  onClose,
  onGone,
  children,
}: PlayerSheetProps & { readonly onGone: () => void }) {
  const intl = useIntl();
  const overlay = useRef<HTMLDivElement>(null);
  const surface = useRef<HTMLElement>(null);
  const beganBeside = useRef(false);
  const latest = useRef({ onClose, onGone });
  useEffect(() => {
    latest.current = { onClose, onGone };
  });
  const { handlers, wasPull } = usePullDown({
    limit: 90,
    moves: (head) => head.closest<HTMLElement>('[role="dialog"]'),
    staysAway: true,
    onPulled: onClose,
  });

  useLayoutEffect(() => {
    const [over, sheet] = [overlay.current, surface.current];
    if (!isOpen || over === null || sheet === null) return undefined;
    const before = document.activeElement;
    const show = hideTheRest(over);
    sheet.style.removeProperty('translate');
    sheet.focus({ preventScroll: true });
    const onKeyDown = (event: KeyboardEvent) => {
      const target = event.target as Node;
      // A menu or a dialog that was opened from the sheet closes first.
      if (event.key !== 'Escape' || event.defaultPrevented || !(target === document.body || over.contains(target))) return;
      latest.current.onClose();
    };
    document.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('keydown', onKeyDown);
      show();
      if (before instanceof HTMLElement && before.isConnected) before.focus({ preventScroll: true });
    };
  }, [isOpen]);

  useEffect(() => {
    if (isOpen) return undefined;
    const timer = window.setTimeout(() => latest.current.onGone(), WAY_OUT_MS);
    return () => window.clearTimeout(timer);
  }, [isOpen]);

  const motion = isOpen ? { 'data-entering': '' } : { 'data-exiting': '' };
  return (
    <div ref={overlay} className={styles.overlay} {...motion} inert={!isOpen}>
      <div
        className={styles.beside}
        aria-hidden="true"
        // The click that ends the tap on the key of this sheet did not begin here.
        onPointerDown={() => {
          beganBeside.current = true;
        }}
        onClick={() => {
          if (beganBeside.current) onClose();
        }}
      />
      <section
        ref={surface}
        role="dialog"
        aria-modal="true"
        aria-label={label}
        tabIndex={-1}
        className={styles.surface}
        {...motion}
      >
        <div className={styles.light} {...litProps(light)}>
          <div className={styles.head} data-sheet-head="" {...handlers}>
            <Button
              className={styles.grip}
              aria-label={intl.formatMessage({ id: 'common.action.close' })}
              onPress={(event) => {
                if (!(event.pointerType === 'touch' && wasPull())) onClose();
              }}
            />
          </div>
          <div className={styles.body}>{children}</div>
          <p className={vhStyles.visuallyHidden} aria-live="polite">
            {announcement}
          </p>
        </div>
      </section>
    </div>
  );
}
