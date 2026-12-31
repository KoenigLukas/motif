import { useState } from 'react';
import { useIntl } from 'react-intl';
import { useNavigate, useParams } from 'react-router';
import type { PlaybackSession } from '../../api';
import { UUID_PATTERN } from '../../api/ids';
import { ErrorAlert, Pane, sessionCoverUrl, SkeletonList } from '../../components';
import { useFocusHelpers } from '../../hooks/useFocusHelpers';
import { usePageTitle } from '../../hooks/usePageTitle';
import { useSession } from '../../session/SessionContext';
import { litProps, usePageLight, useSessionLight } from '../../theme';
import { SessionCover } from '../shared/SessionCover';
import { MissingSession, PlaybackSessionView } from './PlaybackSessionView';
import { sessionWave, sortSessionsNewestFirst, waitsForPhone } from './playbackPresentation';
import { useChosenPlayback, useSwitchPlayback } from './player/ChosenPlayback';
import { CoverDeck } from './player/CoverDeck';
import { LyricsPlace } from './player/LyricsPlace';
import { PlayingSwitcher } from './player/PlayingSwitcher';
import { QuietPlaying } from './player/QuietPlaying';
import { useIsPhonePlayer } from './player/usePlayerPlaces';
import vhStyles from '../../components/visuallyHidden.module.css';
import styles from './player/Playing.module.css';

/** Playing without one playback to show: nothing plays, or the others wait for a choice. */
function WithoutPlayback({ onChoose }: { readonly onChoose: (sessionId: string) => void }) {
  const intl = useIntl();
  const { sessions, sessionsError, isSessionsLoading, refreshSessions } = useSession();
  const title = intl.formatMessage({ id: 'playback.list.heading' });
  usePageTitle(intl.formatMessage({ id: 'shell.title.format' }, { screen: title }));
  const retry = () => void refreshSessions();
  const asks = sessions.length > 0;
  return (
    <div className={styles.without}>
      <h1 className={asks ? styles.ask : vhStyles.visuallyHidden} tabIndex={-1}>
        {asks ? intl.formatMessage({ id: 'shell.playbackBar.selectionEnded' }) : title}
      </h1>
      {sessionsError ? <ErrorAlert error={sessionsError} onRetry={retry} fills /> : null}
      {asks ? (
        <PlayingSwitcher sessions={[...sortSessionsNewestFirst(sessions)].reverse()} shownId={undefined} large onChoose={onChoose} />
      ) : sessionsError ? null : isSessionsLoading ? (
        <SkeletonList statusText={intl.formatMessage({ id: 'playback.list.loading' })} onRetry={retry} />
      ) : (
        <QuietPlaying />
      )}
    </div>
  );
}

/**
 * Playing, at `/playback` and `/playback/:sessionId` (FEAT-162): the chosen playback with the switcher
 * between everything that plays. An address with an ID makes that playback the chosen one. When the
 * chosen one ends it stays, saying so, until the user chooses; the page never turns to another by itself.
 */
export function PlaybackSessionPage() {
  const intl = useIntl();
  const navigate = useNavigate();
  const { sessionId: named } = useParams<{ sessionId: string }>();
  const { sessions } = useSession();
  const { chosen, isPicked } = useChosenPlayback();
  const switchTo = useSwitchPlayback();
  const { focusMainHeading } = useFocusHelpers();
  const isPhone = useIsPhonePlayer();
  const [queuePlace, setQueuePlace] = useState<HTMLElement | null>(null);

  const [missingId, setMissingId] = useState<string | null>(null);

  // The playback shown last: after its end nothing is chosen, and the page still shows how it ended.
  const [held, setHeld] = useState<PlaybackSession | null>(null);
  // The page turns only to what the user chose in this tab. A playback that somebody else starts, or this user
  // on another device, is offered by the switcher, and so is one that comes back to the list.
  const turnsTo = held === null || isPicked ? chosen?.id : undefined;
  const shownId = named ?? turnsTo ?? held?.id;
  const listed = sessions.find((session) => session.id === shownId) ?? null;
  if (listed !== null && listed !== held) setHeld(listed);
  const shown = listed ?? (held?.id === shownId ? held : null);
  const { light } = useSessionLight(listed, listed && sessionCoverUrl(listed));
  usePageLight(isPhone ? light : null);

  if (named !== undefined && (named === missingId || !UUID_PATTERN.test(named))) {
    return <MissingSession />;
  }
  if (shownId === undefined) {
    return (
      <WithoutPlayback
        onChoose={(id) => {
          switchTo(id);
          // The pane that was pressed is gone.
          focusMainHeading();
        }}
      />
    );
  }

  const byStart = [...sortSessionsNewestFirst(sessions)].reverse();
  const asks = listed === null && held?.id === shownId && sessions.length > 0;
  const hasSwitcher = sessions.length > 1 || asks;
  const isLow = listed === null || sessionWave(listed) !== 'moving';
  const leave = () => {
    // Not the key of the location: a switch replaces the first entry too and gives it a new one.
    const entry = (window.history.state as { readonly idx?: number } | null)?.idx ?? 0;
    if (entry > 0) void navigate(-1);
    else void navigate('/rooms');
  };
  return (
    <>
      {/* On a phone the page is the player: its light fills the screen, and stays when a finger pulls the player down. */}
      {isPhone && light ? (
        <div className={styles.screenLight} data-player-light="" data-low={isLow ? '' : undefined} {...litProps(light)} />
      ) : null}
      <div className={styles.page} data-player="">
        <Pane
          light={light}
          low={isLow}
          className={styles.stage}
          data-over={(shown !== null && listed === null) || undefined}
          data-waits={(listed !== null && waitsForPhone(listed)) || undefined}
          data-switches={hasSwitcher || undefined}
        >
          {hasSwitcher ? <PlayingSwitcher sessions={byStart} shownId={shownId} onChoose={switchTo} /> : null}
          {shown === null ? (
            <div className={styles.coverLoading} />
          ) : (
            <LyricsPlace session={listed ?? undefined} className={isPhone ? undefined : styles.cover}>
              {isPhone ? (
                <CoverDeck sessions={byStart} shown={shown} onChoose={switchTo} onLeave={leave} />
              ) : (
                <SessionCover session={shown} moving={!isLow} className={styles.cover} full />
              )}
            </LyricsPlace>
          )}
          <PlaybackSessionView
            key={shownId}
            sessionId={shownId}
            listed={listed}
            light={light}
            queuePlace={queuePlace}
            onMissing={setMissingId}
          />
        </Pane>
        {isPhone ? null : (
          <div
            ref={setQueuePlace}
            className={styles.queuePane}
            data-low={isLow ? '' : undefined}
            {...litProps(light)}
          />
        )}
        <p role="status" className={vhStyles.visuallyHidden}>
          {asks ? intl.formatMessage({ id: 'shell.playbackBar.selectionEnded' }) : ''}
        </p>
      </div>
    </>
  );
}
