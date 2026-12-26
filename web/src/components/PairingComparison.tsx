import { useId } from 'react';
import { useIntl } from 'react-intl';
import { Alert } from './Alert';
import { Button } from './Button';
import { joinClasses } from './classNames';
import styles from './PairingComparison.module.css';
import vhStyles from './visuallyHidden.module.css';

export type PairingComparisonState =
  | 'shown'
  | 'answering'
  /** The starter confirmed; the phone's user has still to (`status` accepted). */
  | 'accepted'
  /** The attempt failed (`status` failed): the phone has to ask again. */
  | 'failed'
  /** The answer found the attempt over (`409 pairing_attempt_expired`). */
  | 'invalid'
  | 'expired';

export interface PairingComparisonProps {
  /** The six-digit comparison code, for example "482913". Shown as two groups of three. */
  code: string;
  state: PairingComparisonState;
  /** While `answering`: which button was pressed, so it reads "Confirming..." or "Refusing...". */
  pendingAnswer?: 'accept' | 'refuse';
  /** Remaining time as text, for example "0:42". Shown as "Valid for 0:42." while `shown` or `answering`. */
  validFor?: string;
  /** A stale answer (409): the same attempt is still valid, so the card stays with this warning above it. */
  staleNotice?: string;
  /** Fires with the user's answer. Never called automatically. */
  onAnswer: (accept: boolean) => void;
  className?: string;
}

/** "482913" becomes "482 913". */
export function formatComparisonCode(code: string): string {
  return code.length === 6 ? `${code.slice(0, 3)} ${code.slice(3)}` : code;
}

/**
 * The Bluetooth comparison card (start-playback SP-17 to SP-19; FR-AUDIO-002, ADR 0077, D-194): a labelled
 * region, not a modal; focus is not moved. The server sends the code only to the starter.
 */
export function PairingComparison({
  code,
  state,
  pendingAnswer,
  validFor,
  staleNotice,
  onAnswer,
  className,
}: PairingComparisonProps) {
  const intl = useIntl();
  const headingId = useId();
  const expired = state === 'expired';
  const spacedCode = code.split('').join(' ');
  const spoken = expired
    ? intl.formatMessage({ id: 'components.pairing.spokenExpired' }, { code: spacedCode })
    : spacedCode;
  const answering = state === 'answering';
  const accepted = state === 'accepted';
  const showCode = state === 'shown' || answering || expired || accepted;

  return (
    <section
      aria-labelledby={headingId}
      aria-busy={answering || undefined}
      className={joinClasses(styles.pairing, className)}
    >
      <h3 id={headingId} className={styles.heading}>
        {intl.formatMessage({ id: 'components.pairing.heading' })}
      </h3>
      {state === 'shown' ? (
        <p role="status" className={vhStyles.visuallyHidden}>
          {intl.formatMessage({ id: 'components.pairing.wantsToPair' })}
        </p>
      ) : null}
      {staleNotice && (state === 'shown' || answering) ? (
        <Alert variant="warning" title={staleNotice} />
      ) : null}
      {state === 'failed' ? (
        <Alert variant="info" title={intl.formatMessage({ id: 'components.pairing.failedNote' })} />
      ) : null}
      {state === 'invalid' ? (
        <Alert variant="info" title={intl.formatMessage({ id: 'components.pairing.invalidNote' })} />
      ) : null}
      {showCode ? (
        <>
          {!expired && !accepted ? (
            <p className={styles.question}>{intl.formatMessage({ id: 'components.pairing.question' })}</p>
          ) : null}
          <p className={joinClasses(styles.code, expired && styles.expired)}>
            <span aria-hidden="true">{formatComparisonCode(code)}</span>
            <span className={vhStyles.visuallyHidden}>{spoken}</span>
          </p>
          {accepted ? (
            <p className={styles.question} role="status">
              {intl.formatMessage({ id: 'components.pairing.confirmToo' })}
            </p>
          ) : null}
          {expired ? (
            <p>{intl.formatMessage({ id: 'components.pairing.expiredNote' })}</p>
          ) : accepted ? null : (
            <>
              {validFor ? (
                <p className={styles.note}>
                  {intl.formatMessage({ id: 'components.pairing.validFor' }, { time: validFor })}
                </p>
              ) : null}
              <div className={styles.actions}>
                <Button
                  variant="primary"
                  isPending={answering && pendingAnswer === 'accept'}
                  isDisabled={answering && pendingAnswer !== 'accept'}
                  onPress={() => onAnswer(true)}
                >
                  {intl.formatMessage({
                    id:
                      answering && pendingAnswer === 'accept'
                        ? 'components.pairing.confirming'
                        : 'components.pairing.yes',
                  })}
                </Button>
                <Button
                  isPending={answering && pendingAnswer === 'refuse'}
                  isDisabled={answering && pendingAnswer !== 'refuse'}
                  onPress={() => onAnswer(false)}
                >
                  {intl.formatMessage({
                    id:
                      answering && pendingAnswer === 'refuse'
                        ? 'components.pairing.refusing'
                        : 'components.pairing.no',
                  })}
                </Button>
              </div>
              <p className={styles.note}>{intl.formatMessage({ id: 'components.pairing.confirmToo' })}</p>
            </>
          )}
        </>
      ) : null}
    </section>
  );
}
