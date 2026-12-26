import { useId } from 'react';
import { useIntl, type IntlShape } from 'react-intl';
import { AlertErrorIcon, AlertSuccessIcon, CircleHelpIcon } from '../icons';
import { Button } from './Button';
import { joinClasses } from './classNames';
import styles from './StopResultPanel.module.css';

export type StopMemberResult = 'confirmed' | 'unconfirmed' | 'refused';

export interface StopResultMember {
  /** Speaker name as the screen holds it ("1 other speaker" when unknown). */
  name: string;
  result: StopMemberResult;
}

export interface StopResultPanelProps {
  /** Name of the playback's origin, for example "Patio". */
  targetName: string;
  members: StopResultMember[];
  /** Dismiss button. Left out when the panel must stay. */
  onDismiss?: () => void;
  /** "Try stop again" after a refusal (ST-5). Shown only when some member refused. */
  onRetry?: () => void;
  isRetrying?: boolean;
  className?: string;
}

/** "Grill", "Grill and Loft", "Grill, Loft and Deck" (German: "und"). */
function joinStopNames(intl: IntlShape, names: string[]): string {
  if (names.length <= 1) {
    return names.join('');
  }
  return intl.formatMessage(
    { id: 'components.stopResult.joinNames' },
    { head: names.slice(0, -1).join(', '), last: names[names.length - 1] ?? '' },
  );
}

/**
 * Result of Stop (stop-playback ST-3 to ST-5): which speakers confirmed, which did not, which refused. PROVISIONAL for
 * `unconfirmed` and `refused` (ADR 0004). A speaker that did not confirm is never called silent (D-048).
 */
export function StopResultPanel({
  targetName,
  members,
  onDismiss,
  onRetry,
  isRetrying = false,
  className,
}: StopResultPanelProps) {
  const intl = useIntl();
  const headingId = useId();
  const refused = members.filter((m) => m.result === 'refused').map((m) => m.name);
  const unconfirmed = members.filter((m) => m.result === 'unconfirmed').map((m) => m.name);
  const failed = refused.length > 0;
  const partial = !failed && unconfirmed.length > 0;
  const tone = failed ? styles.failed : partial ? styles.partial : styles.ok;

  let heading = intl.formatMessage({ id: 'components.stopResult.stopped' }, { target: targetName });
  let body: string | null = null;
  if (failed) {
    heading = intl.formatMessage({ id: 'components.stopResult.failedHeading' });
    body = intl.formatMessage(
      { id: 'components.stopResult.failedBody' },
      { names: joinStopNames(intl, refused), count: refused.length },
    );
  } else if (partial) {
    body = intl.formatMessage(
      { id: 'components.stopResult.partialBody' },
      { names: joinStopNames(intl, unconfirmed), count: unconfirmed.length },
    );
  }

  return (
    <section
      aria-labelledby={headingId}
      role={failed ? 'alert' : 'status'}
      data-result={failed ? 'refused' : partial ? 'unconfirmed' : 'confirmed'}
      className={joinClasses(styles.panel, tone, className)}
    >
      <h3 id={headingId} className={styles.heading}>
        {heading}
      </h3>
      {body ? <p className={styles.body}>{body}</p> : null}
      <ul className={styles.lines}>
        {members.map((member, index) => (
          <li key={`${member.name}-${index}`} className={styles.line}>
            <span aria-hidden="true" className={styles.icon}>
              {member.result === 'confirmed' ? (
                <AlertSuccessIcon size="sm" />
              ) : member.result === 'unconfirmed' ? (
                <CircleHelpIcon size="sm" />
              ) : (
                <AlertErrorIcon size="sm" />
              )}
            </span>
            <span>
              {intl.formatMessage(
                {
                  id:
                    member.result === 'confirmed'
                      ? 'components.stopResult.memberConfirmed'
                      : member.result === 'unconfirmed'
                        ? 'components.stopResult.memberUnconfirmed'
                        : 'components.stopResult.memberRefused',
                },
                { name: member.name },
              )}
            </span>
          </li>
        ))}
      </ul>
      {onRetry && failed ? (
        <div className={styles.actions}>
          <Button variant="primary" isPending={isRetrying} onPress={onRetry}>
            {intl.formatMessage({
              id: isRetrying ? 'components.stopResult.stopping' : 'components.stopResult.tryAgain',
            })}
          </Button>
        </div>
      ) : null}
      {onDismiss ? (
        <div className={styles.actions}>
          <Button onPress={onDismiss}>{intl.formatMessage({ id: 'common.action.dismiss' })}</Button>
        </div>
      ) : null}
    </section>
  );
}
