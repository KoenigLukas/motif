import { forwardRef, type ReactElement } from 'react';
import { renderPrimaryAction, type PrimaryAction } from './actionTypes';
import { DetailsDisclosure } from './DetailsDisclosure';
import styles from './FullPageState.module.css';
import { Gate } from './Gate';
import { StateScene } from './StateScene';

export interface FullPageStateProps {
  title: string;
  /** What to know or do; left out when the title and `statusText` say it. */
  body?: string;
  secondaryText?: string;
  /** Collapsed "Details" disclosure, for example "Code: invitation_invalid" (M2). */
  details?: string;
  /** The page goes on by itself: a polite status line, and the ball rolls. */
  statusText?: string;
  action?: PrimaryAction | ReactElement;
  /** Without the navigation: the state is the whole screen, a `Gate`. */
  showBrandHeader?: boolean;
  headingId?: string;
  className?: string;
}

/** One state instead of a page: a `Gate` before the sign-in, a `StateScene` inside the shell. The ref goes to the `h1`. */
export const FullPageState = forwardRef<HTMLHeadingElement, FullPageStateProps>(function FullPageState(
  { title, body, secondaryText, details, statusText, action, showBrandHeader = false, headingId, className },
  ref,
) {
  const more = (
    <>
      {secondaryText ? <p className={styles.muted}>{secondaryText}</p> : null}
      {statusText ? (
        <p role="status" className={styles.muted}>
          {statusText}
        </p>
      ) : null}
      {details ? <DetailsDisclosure details={details} className={styles.details} /> : null}
    </>
  );
  if (!showBrandHeader) {
    return (
      <StateScene ref={ref} art="orb" orb={statusText ? 'beat' : 'gone'} level={1} title={title} text={body} action={action} headingId={headingId} className={className}>
        {more}
      </StateScene>
    );
  }
  const renderedAction = renderPrimaryAction(action);
  return (
    <Gate ref={ref} title={title} logo={statusText ? 'roll' : 'gone'} headingId={headingId}>
      <div className={styles.words}>
        {body ? <p>{body}</p> : null}
        {more}
      </div>
      {renderedAction ? <div className={styles.action}>{renderedAction}</div> : null}
    </Gate>
  );
});
