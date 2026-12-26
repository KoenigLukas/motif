import { useEffect, useState } from 'react';
import { useIntl } from 'react-intl';
import vhStyles from '../../components/visuallyHidden.module.css';
import { CheckIcon } from '../../icons';
import styles from './PasswordChecks.module.css';
import { passwordRules } from './accountRules';

/** A screen reader hears the state of the rules only after this pause in their changes. */
export const CHECKS_SAID_AFTER_MS = 1000;

export interface PasswordChecksProps {
  /** Id of the rules alone, for the field's `aria-describedby`: a text that never changes while typing. */
  readonly id: string;
  readonly value: string;
}

/**
 * The rules of a new password that tick themselves off (FR-APP-010, FR-AUTH-010). A met rule has a
 * tick in a filled ball, an open one an empty ring, and both say their state in text. While typing nothing
 * is announced; one polite sentence follows when the state of the rules has settled.
 */
export function PasswordChecks({ id, value }: PasswordChecksProps) {
  const intl = useIntl();
  const rules = passwordRules(intl).map((rule) => ({ ...rule, isMet: value !== '' && rule.test(value) }));
  const open = rules.filter((rule) => !rule.isMet).map((rule) => rule.label);

  const state =
    value === ''
      ? ''
      : open.length === 0
        ? intl.formatMessage({ id: 'account.rules.checksMet' })
        : intl.formatMessage({ id: 'account.rules.checksOpen' }, { rules: open.join(', ') });
  const [said, setSaid] = useState('');
  useEffect(() => {
    const timer = window.setTimeout(() => setSaid(state), CHECKS_SAID_AFTER_MS);
    return () => window.clearTimeout(timer);
  }, [state]);

  return (
    <div className={styles.checks}>
      <div role="group" aria-label={intl.formatMessage({ id: 'components.passwordField.rules' })} className={styles.list}>
        {rules.map((rule) => (
          <p key={rule.id} data-met={rule.isMet} className={styles.check}>
            <span className={styles.ball} aria-hidden="true">
              {rule.isMet ? <CheckIcon size="sm" /> : null}
            </span>
            <span>
              {rule.label}
              <span className={vhStyles.visuallyHidden}>
                {intl.formatMessage({
                  id:
                    value === ''
                      ? 'components.passwordField.notChecked'
                      : rule.isMet
                        ? 'components.passwordField.met'
                        : 'components.passwordField.notMet',
                })}
              </span>
            </span>
          </p>
        ))}
      </div>
      <span id={id} hidden>
        {rules.map((rule) => rule.label).join('. ')}
      </span>
      <span className={vhStyles.visuallyHidden} aria-live="polite" data-testid="password-checks-said">
        {said}
      </span>
    </div>
  );
}
