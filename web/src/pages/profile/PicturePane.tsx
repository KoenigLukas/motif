import { useRef, useState, type KeyboardEvent } from 'react';
import { Button as RacButton } from 'react-aria-components';
import { useIntl } from 'react-intl';
import { callApi, type Me, type MotifApiClient } from '../../api';
import { Avatar, SectionPane, SkeletonList } from '../../components';
import vhStyles from '../../components/visuallyHidden.module.css';
import type { NormalizedApiError } from '../../errors';
import type { MessageId } from '../../i18n';
import type { Load } from '../../hooks/useResource';
import { errorTextFor } from '../shared/errorText';
import { useLateNotice } from '../shared/useLateNotice';
import { ErrorNotice } from './ErrorNotice';
import styles from './Profile.module.css';

/** The texts of the built-in keys, so the faces follow the interface language. */
const FACE_NAMES: Readonly<Record<string, MessageId>> = {
  cat: 'components.avatar.cat',
  dog: 'components.avatar.dog',
  fox: 'components.avatar.fox',
  bear: 'components.avatar.bear',
  panda: 'components.avatar.panda',
  rabbit: 'components.avatar.rabbit',
  owl: 'components.avatar.owl',
  penguin: 'components.avatar.penguin',
  frog: 'components.avatar.frog',
  koala: 'components.avatar.koala',
};

/** The arrow keys between the faces, as in a radio group. */
const STEPS: Readonly<Record<string, number | undefined>> = { ArrowRight: 1, ArrowDown: 1, ArrowLeft: -1, ArrowUp: -1 };

export interface AvatarOptionItem {
  readonly key: string;
  readonly label: string;
}

export interface PickedFace {
  /** Null is the first letter. */
  readonly key: string | null;
}

export interface PicturePaneProps {
  readonly api: MotifApiClient;
  readonly profile: Me;
  readonly avatars: { readonly state: Load<readonly AvatarOptionItem[]>; readonly retry: () => void; readonly refresh: () => unknown };
  /** The face tapped and not yet saved; null when nothing is on its way. The head shows it too (ADR 0145). */
  readonly picked: PickedFace | null;
  readonly onPick: (face: PickedFace | null) => void;
  /** The server confirmed the new picture. */
  readonly onSaved: (profile: Me) => void;
  /** A failure that may have changed state (E18): the page re-reads getMe. */
  readonly onReread: () => void;
}

/**
 * The picture of the profile (PA-3): the first letter and the built-in faces. A tap shows and saves at once,
 * also in the head (ADR 0145), and a failure puts the old face back with its message. The faces are one tab stop: arrow keys move between them without saving, Enter or
 * Space chooses.
 */
export function PicturePane({ api, profile, avatars, picked: saving, onPick: setSaving, onSaved, onReread }: PicturePaneProps) {
  const intl = useIntl();
  const late = useLateNotice();
  const [error, setError] = useState<NormalizedApiError | null>(null);
  // A save runs. `saving` follows a render later, and a tap can come before that.
  const isRunning = useRef(false);
  // The last face tapped while a save ran.
  const lastTap = useRef<{ readonly key: string | null } | null>(null);
  // The face the focus is on; the group is one tab stop.
  const [focused, setFocused] = useState<{ readonly key: string | null } | null>(null);
  const shown = saving ? saving.key : profile.avatar;

  const save = async (first: string | null) => {
    let key = first;
    isRunning.current = true;
    try {
      for (;;) {
        setError(null);
        const body = { avatar: key };
        const result = await callApi(() => api.client.PATCH('/me', { body }));
        // A tap while the save ran goes out next, and only the last answer is told. After a sign-out nothing more is sent.
        const tap = lastTap.current;
        lastTap.current = null;
        const next = tap !== null && tap.key !== key && late.isSameUser() ? tap : null;
        if (result.ok) {
          onSaved(result.data);
        } else if (result.error.code === 'validation_failed') {
          // E4: the key was refused; keep the confirmed picture and re-read the choices.
          void avatars.refresh();
        } else if (result.error.kind === 'network' || result.error.code === 'internal_error') {
          // E18: the save may have reached the server before the connection dropped.
          onReread();
        }
        if (next) {
          key = next.key;
          continue;
        }
        if (result.ok) {
          late.tell({ variant: 'success', title: intl.formatMessage({ id: 'profile.avatar.saved' }) });
        } else if (late.isHere()) {
          setError(result.error);
        } else {
          late.tell({ variant: 'danger', title: errorTextFor(intl, result.error) });
        }
        return;
      }
    } finally {
      isRunning.current = false;
      setSaving(null);
    }
  };

  const choose = (key: string | null) => {
    if (isRunning.current) {
      lastTap.current = { key };
      setSaving({ key });
      return;
    }
    // While the page still says "saving", its confirmed picture is an old one too.
    if (saving || key !== profile.avatar) {
      setSaving({ key });
      void save(key);
    }
  };

  const faceName = (option: AvatarOptionItem) => {
    const known = Object.hasOwn(FACE_NAMES, option.key) ? FACE_NAMES[option.key] : undefined;
    return known ? intl.formatMessage({ id: known }) : option.label;
  };
  const moveFocus = (event: KeyboardEvent<HTMLDivElement>) => {
    const step = STEPS[event.key];
    if (step === undefined || event.altKey || event.ctrlKey || event.metaKey) {
      return;
    }
    event.preventDefault();
    const faces = [...event.currentTarget.querySelectorAll('button')];
    const from = faces.findIndex((button) => button === document.activeElement);
    faces[(from + step + faces.length) % faces.length]?.focus();
  };

  const face = (key: string | null, name: string, tabStop: string | null) => (
    <RacButton
      key={key ?? 'initials'}
      className={styles.face}
      aria-pressed={shown === key}
      aria-label={name}
      excludeFromTabOrder={key !== tabStop}
      onFocus={() => setFocused({ key })}
      onBlur={() => setFocused(null)}
      onPress={() => choose(key)}
    >
      <Avatar avatarKey={key} name={profile.username} className={styles.faceArt} />
    </RacButton>
  );

  let content;
  if (avatars.state.status === 'loading') {
    content = <SkeletonList statusText={intl.formatMessage({ id: 'profile.avatar.loading' })} rows={2} />;
  } else if (avatars.state.status === 'error') {
    content = <ErrorNotice error={avatars.state.error} onRetry={() => avatars.retry()} />;
  } else {
    const options = avatars.state.data;
    // The face with the focus, else the chosen one; the first letter when the chosen one is not in the list.
    const wanted = focused ? focused.key : shown;
    const tabStop = options.some((option) => option.key === wanted) ? wanted : null;
    content = (
      <>
        {error ? <ErrorNotice error={error} /> : null}
        {/* The arrow keys come from the faces in the group. */}
        {/* eslint-disable-next-line jsx-a11y/no-noninteractive-element-interactions */}
        <div role="group" aria-label={intl.formatMessage({ id: 'profile.avatar.choose' })} className={styles.faces} onKeyDown={moveFocus}>
          {face(null, intl.formatMessage({ id: 'components.avatarPicker.initials' }), tabStop)}
          {options.map((option) => face(option.key, faceName(option), tabStop))}
        </div>
        <span className={vhStyles.visuallyHidden} aria-live="polite">
          {saving ? intl.formatMessage({ id: 'profile.avatar.saving' }) : ''}
        </span>
      </>
    );
  }
  return <SectionPane title={intl.formatMessage({ id: 'profile.avatar.title' })}>{content}</SectionPane>;
}
