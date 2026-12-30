import { useId, useState, type ReactNode } from 'react';
import { useIntl, type IntlShape } from 'react-intl';
import { Checkbox, Link, TextField } from '../../components';
import { AlertErrorIcon } from '../../icons';
import styles from './AdminSpotify.module.css';

const SOLOIST_HELP_URL = 'https://developer.spotify.com/documentation/soloist';
const SPOTIFY_TERMS_URL = 'https://www.spotify.com/legal/end-user-agreement/';
/** `SpotifyKeyRequest.key`: printable ASCII without spaces, at most 4096 characters. */
const KEY_PATTERN = /^[!-~]{1,4096}$/;

/** An inline link to another site, in a new tab. */
export function externalLink(href: string) {
  return function renderLink(chunks: ReactNode[]) {
    return (
      <Link href={href} target="_blank" rel="noopener noreferrer">
        {chunks}
      </Link>
    );
  };
}

function keyProblem(intl: IntlShape, key: string): string | undefined {
  if (key === '') {
    return intl.formatMessage({ id: 'admin.spotify.keyMissing' });
  }
  return KEY_PATTERN.test(key) ? undefined : intl.formatMessage({ id: 'admin.spotify.keyInvalid' });
}

export interface SpotifyKeyDraft {
  readonly key: string;
  readonly isAccepted: boolean;
  readonly keyError: string | undefined;
  readonly termsError: string | undefined;
  readonly setKey: (key: string) => void;
  readonly setAccepted: (accepted: boolean) => void;
  /**
   * The key to send, or null when a field is wrong. The field is empty afterwards, whatever the answer: the key is
   * held nowhere once it is on its way.
   */
  readonly take: () => string | null;
  readonly clear: () => void;
}

export function useSpotifyKeyDraft(): SpotifyKeyDraft {
  const intl = useIntl();
  const [key, setKeyValue] = useState('');
  const [isAccepted, setAcceptedValue] = useState(false);
  const [keyError, setKeyError] = useState<string | undefined>(undefined);
  const [termsError, setTermsError] = useState<string | undefined>(undefined);
  return {
    key,
    isAccepted,
    keyError,
    termsError,
    setKey: (next) => {
      setKeyValue(next);
      setKeyError(undefined);
    },
    setAccepted: (next) => {
      setAcceptedValue(next);
      setTermsError(undefined);
    },
    take: () => {
      const sent = key.trim();
      const problem = keyProblem(intl, sent);
      const terms = isAccepted ? undefined : intl.formatMessage({ id: 'admin.spotify.termsMissing' });
      setKeyError(problem);
      setTermsError(terms);
      if (problem || terms) {
        return null;
      }
      setKeyValue('');
      return sent;
    },
    clear: () => {
      setKeyValue('');
      setAcceptedValue(false);
      setKeyError(undefined);
      setTermsError(undefined);
    },
  };
}

/** The key and the acceptance of Spotify's terms, for the first key and for a new one. */
export function SpotifyKeyFields({ draft }: { readonly draft: SpotifyKeyDraft }) {
  const intl = useIntl();
  const termsErrorId = useId();
  return (
    <div className={styles.fields}>
      <TextField
        label={intl.formatMessage({ id: 'admin.spotify.key' })}
        type="password"
        autoComplete="off"
        autoCapitalize="off"
        spellCheck="false"
        isRequired
        value={draft.key}
        onChange={draft.setKey}
        error={draft.keyError}
      />
      <div>
        <Checkbox
          isRequired
          validationBehavior="aria"
          isSelected={draft.isAccepted}
          onChange={draft.setAccepted}
          isInvalid={Boolean(draft.termsError)}
          aria-describedby={draft.termsError ? termsErrorId : undefined}
        >
          {intl.formatMessage({ id: 'admin.spotify.accept' })}
        </Checkbox>
        {draft.termsError ? (
          <p id={termsErrorId} className={styles.fieldError}>
            <AlertErrorIcon size="sm" />
            <span>{draft.termsError}</span>
          </p>
        ) : null}
        <p className={styles.text}>
          {intl.formatMessage({ id: 'admin.spotify.terms' }, { a: externalLink(SPOTIFY_TERMS_URL) })}
        </p>
      </div>
    </div>
  );
}

/** What the experiment does and needs, above the field of the first key. */
export function SpotifyIntro() {
  const intl = useIntl();
  return (
    <>
      <p className={styles.text}>{intl.formatMessage({ id: 'admin.spotify.intro' })}</p>
      <p className={styles.text}>{intl.formatMessage({ id: 'admin.spotify.introKey' })}</p>
      <p className={styles.text}>
        {intl.formatMessage({ id: 'admin.spotify.keyHelp' }, { a: externalLink(SOLOIST_HELP_URL) })}
      </p>
    </>
  );
}
