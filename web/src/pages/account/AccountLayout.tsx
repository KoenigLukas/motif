import {
  forwardRef,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
} from 'react';
import { useIntl } from 'react-intl';
import { Alert, Button, Checkbox, ErrorAlert, FullPageState, Gate, Link, OneTimeSecret, SkipLink, formatClock } from '../../components';
import { apiErrorTexts, catalogueMessage, catalogueRecovery, type NormalizedApiError } from '../../errors';
import { usePageTitle } from '../../hooks/usePageTitle';
import vhStyles from '../../components/visuallyHidden.module.css';
import accountStyles from './Account.module.css';
import { accountText } from './accountRules';
import type { RetryPause } from './useRetryCountdown';
import { useSubmitInView } from './useSubmitInView';

export interface AccountLayoutProps {
  readonly title: string;
  readonly children: ReactNode;
  /** One quiet line under the pane. */
  readonly after?: ReactNode;
}

/** The door of every account entry page: the skip link and the `Gate`. The ref goes to the `h1` (A7). */
export const AccountLayout = forwardRef<HTMLHeadingElement, AccountLayoutProps>(function AccountLayout(
  { title, after, children },
  ref,
) {
  useSubmitInView();
  return (
    <>
      <SkipLink />
      <Gate ref={ref} title={title} after={after}>
        {children}
      </Gate>
    </>
  );
});

export interface AccountSubmitProps {
  readonly label: string;
  /** Shown while the request is under way. */
  readonly pendingLabel: string;
  readonly isPending: boolean;
  readonly pause: Pick<RetryPause, 'isPaused' | 'secondsLeft'>;
  /** Id of the `SubmitErrorAlert`, which says why the button waits. */
  readonly pauseId: string;
}

/** The one main action of an account form. During a throttle pause it is disabled and counts down (NFR-AUTH-005). */
export const AccountSubmit = forwardRef<HTMLButtonElement, AccountSubmitProps>(function AccountSubmit(
  { label, pendingLabel, isPending, pause, pauseId },
  ref,
) {
  return (
    <Button
      ref={ref}
      type="submit"
      variant="primary"
      fullWidth
      isPending={isPending}
      isDisabled={pause.isPaused}
      aria-describedby={pause.isPaused ? pauseId : undefined}
      className={accountStyles.submit}
    >
      {isPending ? pendingLabel : label}
      {pause.isPaused ? (
        // The name of the button stays; the seconds are in the text it is described by.
        <span className={accountStyles.count} aria-hidden="true">
          {formatClock(pause.secondsLeft * 1000)}
        </span>
      ) : null}
    </Button>
  );
});

/** The quiet way out under the main action. */
export function AccountWayOut({ href, children }: { readonly href: string; readonly children: ReactNode }) {
  return (
    <p className={accountStyles.wayOut}>
      <Link variant="inline" href={href}>
        {children}
      </Link>
    </p>
  );
}

/** Sets the document title while a page state is shown ("<Screen> - motif", A7). */
export function useScreenTitle(title: string): void {
  usePageTitle(`${title} - motif`);
}

export interface SubmitErrorAlertProps {
  /** Id of the wrapper, so a disabled submit can name the pause with aria-describedby. */
  readonly id?: string;
  /** A refusal that names no field (invalid_credentials, network, server fault, origin, C9). */
  readonly error?: NormalizedApiError | null;
  /** A throttle pause; shown instead of the error while it counts down. */
  readonly pause?: Pick<RetryPause, 'message' | 'remaining' | 'details' | 'ended'>;
  /** Overrides of 5.3 for one operation (M4), for example recoverWithResetCode's invalid_credentials. */
  readonly title?: string;
  readonly body?: string;
  /** The submit button counts the seconds (`AccountSubmit`): the line here is for screen readers only. */
  readonly isCountedOnButton?: boolean;
}

/**
 * Inline danger alert at the top of an account form, focusable so a failed submit can move
 * focus to it (A15). During a throttle pause the `role="alert"` text stays fixed and is
 * announced once; the ticking seconds sit outside any live region, and a polite region that
 * is always in the DOM says "You can try again now." once at zero (A14).
 */
export const SubmitErrorAlert = forwardRef<HTMLDivElement, SubmitErrorAlertProps>(
  function SubmitErrorAlert({ id, error, pause, title, body, isCountedOnButton = false }, ref) {
    const intl = useIntl();
    let content: ReactNode = null;
    if (pause?.message) {
      content = (
        <div ref={ref} id={id} tabIndex={-1} className={accountStyles.pauseBlock}>
          <Alert variant="danger" title={pause.message} details={pause.details} />
          <p className={isCountedOnButton ? vhStyles.visuallyHidden : accountStyles.remaining} aria-live="off">
            {pause.remaining}
          </p>
        </div>
      );
    } else if (error) {
      content = (
        <div ref={ref} id={id} tabIndex={-1}>
          <ErrorAlert error={error} title={title} body={body ?? apiErrorTexts(intl, error).recovery ?? undefined} />
        </div>
      );
    }
    return (
      <>
        {content}
        <div
          className={vhStyles.visuallyHidden}
          aria-live="polite"
          aria-atomic="true"
          data-testid="retry-announcement"
        >
          {pause?.ended ?? ''}
        </div>
      </>
    );
  },
);

/**
 * After a throttle pause ran out, the alert that held focus is gone and focus is on the
 * body. Moves it to the first empty field, or to the enabled submit. Focus the user placed
 * elsewhere stays where it is.
 */
export function focusAfterPause(
  fields: readonly (HTMLInputElement | null)[],
  submit: HTMLElement | null,
): void {
  const active = document.activeElement;
  if (active && active !== document.body) {
    return;
  }
  const target = fields.find((field) => field !== null && field.value === '') ?? submit;
  target?.focus();
}

/**
 * Full-page state for an unusable signup or recovery link: no form, only the reason and a
 * way to the sign-in page (signup-and-recovery.md E2, E3; accessibility.md 5.2; CD1 Q4).
 */
export function InvalidLinkState({
  kind,
  code,
}: {
  readonly kind: 'invitation' | 'recovery';
  /** The server code when the server refused the link; undefined when the address had no usable token. */
  readonly code?: 'invitation_invalid' | 'recovery_link_invalid';
}) {
  const intl = useIntl();
  const errorCode = kind === 'invitation' ? 'invitation_invalid' : 'recovery_link_invalid';
  const text = accountText(intl);
  const title =
    kind === 'invitation' ? text.invitationUnavailable : text.recoveryLinkUnavailable;
  useScreenTitle(title);

  return (
    <>
      <SkipLink />
      <FullPageState
        showBrandHeader
        title={title}
        body={catalogueMessage(intl, errorCode)}
        secondaryText={catalogueRecovery(intl, errorCode) ?? undefined}
        details={code ? intl.formatMessage({ id: 'account.notice.pauseDetails' }, { code }) : undefined}
        action={
          <Link variant="primaryButton" href="/signin" routerOptions={{ replace: true }}>
            {intl.formatMessage({ id: 'account.invalidLink.goToSignIn' })}
          </Link>
        }
      />
    </>
  );
}

/**
 * One-time reset-code state (no route; signup-and-recovery.md SR-12 to SR-14, FR-APP-012;
 * wireframes/accounts/reset-code.html). The code lives only in the caller's component state;
 * leaving, Back or reload drops it. CD1 Q1 option B: an optional acknowledgment checkbox
 * that never blocks, and a primary "Go to sign in" that is always enabled and opens /signin
 * with a history replace.
 */
export function ResetCodeScreen({ resetCode }: { readonly resetCode: string }) {
  const intl = useIntl();
  const text = accountText(intl);
  const headingRef = useRef<HTMLHeadingElement>(null);
  const [isAcknowledged, setIsAcknowledged] = useState(false);
  useScreenTitle(intl.formatMessage({ id: 'account.resetCode.title' }));
  useLayoutEffect(() => {
    headingRef.current?.focus();
  }, []);

  return (
    <AccountLayout ref={headingRef} title={intl.formatMessage({ id: 'account.resetCode.title' })}>
      <OneTimeSecret
        className={accountStyles.code}
        label={intl.formatMessage({ id: 'account.resetCode.label' })}
        hideLabel
        value={resetCode}
        warning={text.resetCodeWarning}
        copyLabel={intl.formatMessage({ id: 'account.resetCode.copy' })}
      />
      <Checkbox isSelected={isAcknowledged} onChange={setIsAcknowledged}>
        {text.resetCodeAcknowledge}
      </Checkbox>
      <Link
        variant="primaryButton"
        fullWidth
        className={accountStyles.submit}
        href="/signin"
        routerOptions={{ replace: true }}
      >
        {intl.formatMessage({ id: 'account.resetCode.goToSignIn' })}
      </Link>
    </AccountLayout>
  );
}
