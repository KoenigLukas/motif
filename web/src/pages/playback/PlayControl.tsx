import { useId } from 'react';
import { useIntl } from 'react-intl';
import { Button, Link } from '../../components';
import { AlertInfoIcon, OfflineIcon, PlayIcon } from '../../icons';
import { playControlState, type PlayControlInput, type PlayTarget } from './playText';
import { OriginStop } from './SessionStop';
import styles from './PlaySheet.module.css';
import vhStyles from '../../components/visuallyHidden.module.css';

export interface PlayControlProps extends PlayControlInput {
  /** A list row (secondary button at the row end, outside the row link) or a detail header (primary). */
  readonly layout: 'row' | 'header';
  readonly onPlay: (target: PlayTarget) => void;
  /** The control sits on a Pane: its buttons use the on-pane variant. */
  readonly onPane?: boolean;
}

/**
 * The Play control of a speaker, room or speaker-group row or detail header (start-playback SP-1
 * to SP-4, play-entry.html). Shown only with `rights.use`; follows the item's data as a hint. A
 * disabled Play stays in the tab order (aria-disabled) and is described by its reason text. The
 * origin of a running session shows Open playback in place of Play; its Stop is OriginStop (C5.8).
 */
export function PlayControl({ layout, onPlay, onPane = false, ...input }: PlayControlProps) {
  const reasonId = useId();
  const intl = useIntl();
  const rawState = playControlState(intl, input);
  const { target } = input;
  const wrapClass = layout === 'header' ? styles.headPlay : styles.rowPlay;
  const stopLayout = layout === 'header' ? 'header' : 'row';

  if (rawState.kind === 'hidden') {
    return null;
  }

  if (rawState.kind === 'member' && rawState.sessionId && layout === 'row' && target.kind === 'speaker') {
    // A directory row already shows Playing: no Play, only the session one link away,
    // with the reason as its description (SP-2). Without a session id it falls back to the
    // disabled Play with its visible reason below.
    return (
      <div className={wrapClass}>
        <Link
          variant={onPane ? 'onPane' : 'button'}
          href={`/playback/${rawState.sessionId}`}
          aria-label={intl.formatMessage({ id: 'playback.control.openOn' }, { name: target.name })}
          aria-describedby={reasonId}
        >
          {intl.formatMessage({ id: 'playback.control.open' })}
        </Link>
        <span id={reasonId} className={vhStyles.visuallyHidden}>
          {rawState.reason}
        </span>
      </div>
    );
  }

  // Everywhere else a member state is today's disabled Play with its reason and link.
  const state = rawState.kind === 'member' ? { ...rawState, kind: 'play' as const } : rawState;

  if (state.kind === 'origin') {
    // Stop in place of Play (stop-playback ST-1), with the session one link away.
    if (!state.sessionId) return null;
    const open = (
      <Link
        variant={onPane ? 'onPane' : 'button'}
        href={`/playback/${state.sessionId}`}
        aria-label={layout !== 'header' ? intl.formatMessage({ id: 'playback.control.openOn' }, { name: target.name }) : undefined}
      >
        {intl.formatMessage({ id: 'playback.control.open' })}
      </Link>
    );
    // In the header Open playback sits beside Stop, before Stop's notices (DOM order = drawn order).
    return (
      <div className={wrapClass}>
        <OriginStop
          targetName={target.name}
          sessionId={state.sessionId}
          layout={stopLayout}
          onPane={onPane}
          trailing={layout === 'header' ? open : undefined}
        />
        {layout !== 'header' ? open : null}
      </div>
    );
  }

  const disabled = state.reason !== null;
  const link = state.sessionId ? (
    <>
      {' '}
      <Link variant="inline" href={`/playback/${state.sessionId}`}>
        {intl.formatMessage({ id: 'playback.control.open' })}
      </Link>
    </>
  ) : null;

  return (
    <div className={wrapClass}>
      <Button
        variant={onPane ? 'onPaneMain' : layout === 'header' ? 'primary' : 'secondary'}
        aria-label={intl.formatMessage({ id: 'playback.control.playOn' }, { name: target.name })}
        aria-disabled={disabled ? true : undefined}
        aria-describedby={disabled ? reasonId : undefined}
        className={disabled ? styles.softDisabled : undefined}
        onPress={() => {
          if (!disabled) {
            onPlay(target);
          }
        }}
      >
        <PlayIcon size="sm" />{' '}
        {intl.formatMessage({ id: 'common.action.play' })}
      </Button>
      {/* A speaker row's own Offline badge says it; the sentence stays for a screen reader. */}
      {disabled ? (
        layout !== 'header' ? (
          <p id={reasonId} className={state.offline ? vhStyles.visuallyHidden : styles.note}>
            {state.reason}
            {link}
          </p>
        ) : (
          <p id={reasonId} className={styles.reason}>
            <span aria-hidden="true" className={styles.reasonIcon}>
              {state.offline ? (
                <OfflineIcon size="sm" />
              ) : (
                <AlertInfoIcon size="sm" />
              )}
            </span>
            <span>
              {state.reason}
              {link}
            </span>
          </p>
        )
      ) : null}
    </div>
  );
}
