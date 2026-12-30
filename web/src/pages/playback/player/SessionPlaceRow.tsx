import { useId, type ReactNode } from 'react';
import { Button as RacButton } from 'react-aria-components';
import { useIntl, type IntlShape } from 'react-intl';
import { Badge, EntityIcon, FigureBars, IconButton, Link, memberStatusLabel, memberStatusNote, MemberStatusBadge, SpotifyMark } from '../../../components';
import { CheckIcon, ChevronDownIcon, PlusIcon } from '../../../icons';
import type { PlaybackSession } from '../../../api';
import { usePlaceFigure } from '../../../theme';
import { fileSessionText } from '../fileSessionText';
import { originNameOf } from '../originNames';
import { sessionWave } from '../playbackPresentation';
import { sessionTrack } from '../sessionText';
import { joinNames } from '../../shared/format';
import type { PlaceRow } from './playbackPlaces';
import type { PlaceError } from './usePlaybackPlaces';
import vhStyles from '../../../components/visuallyHidden.module.css';
import styles from './SessionSpeakers.module.css';

/** The figure of the place whose music this one plays, while it sounds. */
function ElsewhereMark({ playbacks }: { readonly playbacks: readonly PlaybackSession[] }) {
  const sounding = playbacks.find((playback) => sessionWave(playback) === 'moving');
  const figure = usePlaceFigure(sounding?.origin.id);
  return figure && sounding ? <FigureBars figure={figure} /> : null;
}

/** What stands beside the name of a place that has no level. */
function stateNote(intl: IntlShape, { state }: PlaceRow): ReactNode {
  switch (state.kind) {
    case 'partly':
      return intl.formatMessage({ id: 'playback.places.partly' }, { present: state.present, total: state.total });
    case 'inUse':
      return intl.formatMessage({ id: 'playback.places.inUse' });
    case 'unavailable':
      return intl.formatMessage({
        id:
          state.reason === 'offline'
            ? 'common.status.offline'
            : state.reason === 'emptyGroup'
              ? 'playback.play.groupEmpty'
              : 'playback.places.noOnlineSpeaker',
      });
    case 'elsewhere': {
      const songs = state.playbacks.map((other) => sessionTrack(other)?.title ?? originNameOf(intl, other));
      return (
        <>
          <ElsewhereMark playbacks={state.playbacks} />
          {state.playbacks.map((other) => (
            <SpotifyMark key={other.id} session={other} />
          ))}
          <span>
            <span className={vhStyles.visuallyHidden}>{intl.formatMessage({ id: 'playback.places.plays' })} </span>
            {joinNames(intl, songs)}
          </span>
        </>
      );
    }
    default:
      return null;
  }
}

export function SessionPlaceRow({
  row,
  caption,
  does,
  level,
  isUnconfirmed,
  isPending,
  isWaiting,
  errors,
  isExplained,
  closed,
  onOpenChange,
  onPress,
}: {
  readonly row: PlaceRow;
  /** Stands above the first row of its section. */
  readonly caption: string | null;
  /** What the playback does, which a member that does the same only says to a screen reader. */
  readonly does: 'playing' | 'paused' | 'ready';
  readonly level: ReactNode;
  readonly isUnconfirmed: boolean;
  readonly isPending: boolean;
  /** The request of another row runs. */
  readonly isWaiting: boolean;
  /** Of the row, and of the speakers it hides. */
  readonly errors: readonly PlaceError[];
  /** The reason a `blocked` button does nothing is shown. */
  readonly isExplained: boolean;
  /** The speakers a closed room hides; null: the row is open, or has nothing to open. */
  readonly closed: readonly PlaceRow[] | null;
  readonly onOpenChange: (isOpen: boolean) => void;
  /** `reason`: the button is blocked, nothing is sent. */
  readonly onPress: (reason: string | null) => void;
}) {
  const intl = useIntl();
  const reasonId = useId();
  const { kind, name, member, state, action, blocked, section } = row;
  // What is wrong with a hidden speaker stands at its closed room, by name.
  const hiddenNotes = (closed ?? []).flatMap(({ member: hidden }) =>
    hidden && memberStatusNote(intl, hidden.status, hidden.speaker.name)
      ? [{ id: hidden.speaker.id, name: hidden.speaker.name, status: memberStatusLabel(intl, hidden.status) }]
      : [],
  );
  // The room and group rows draw the state of one member; its note stands with the speaker itself.
  const stateMember = (state.kind === 'joining' || state.kind === 'failed') && hiddenNotes.length === 0 ? state.member : null;
  const shown = member ?? stateMember;
  const memberNote = member ? memberStatusNote(intl, member.status, member.speaker.name) : undefined;
  const note = level ? null : stateNote(intl, row);
  const reason = blocked ? intl.formatMessage({ id: `playback.places.${blocked}` }) : null;
  const isOut = member === null && (action === 'add' || action === null);
  return (
    <li className={styles.entry} data-place={row.key} data-indented={row.room !== null || undefined} tabIndex={-1}>
      {caption ? <p className={styles.caption}>{caption}</p> : null}
      <div
        className={styles.speaker}
        data-offline={member?.status === 'offline' || state.kind === 'unavailable' ? '' : undefined}
        data-out={(isOut && state.kind !== 'partly') || undefined}
      >
        <span className={styles.name}>
          <EntityIcon kind={kind} entity={row.entity} size="md" />
          {row.speakerId !== null && section !== 'also' ? (
            <Link className={styles.link} href={`/speakers/${row.speakerId}`}>
              {name}
            </Link>
          ) : row.opens ? (
            <RacButton className={styles.link} aria-expanded={closed === null} onPress={() => onOpenChange(closed !== null)}>
              {name}
              <ChevronDownIcon size="sm" />
            </RacButton>
          ) : (
            <span className={styles.label}>{name}</span>
          )}
        </span>
        <div className={styles.aside}>
          {level ? <div className={styles.level}>{level}</div> : null}
          {note ? <p className={styles.standing}>{note}</p> : null}
        </div>
        {action ? (
          <IconButton
            className={styles.toggle}
            aria-label={intl.formatMessage({ id: action === 'add' ? 'playback.places.add' : 'playback.places.takeOut' }, { kind, name })}
            variant={action === 'add' ? 'secondary' : 'primary'}
            isPending={isPending}
            aria-disabled={blocked !== null || isWaiting || undefined}
            aria-describedby={isExplained ? reasonId : undefined}
            onPress={() => onPress(reason)}
          >
            {action === 'add' ? <PlusIcon /> : <CheckIcon size="sm" />}
          </IconButton>
        ) : null}
        <span className={styles.state}>
          {shown === null ? null : shown.status === 'playing' ? (
            <span className={vhStyles.visuallyHidden}>{intl.formatMessage({ id: `playback.state.${does}` })}</span>
          ) : (
            <MemberStatusBadge status={shown.status} />
          )}
          {isUnconfirmed ? <Badge variant="warning" label={fileSessionText(intl).CHECK_SPEAKER_TEXT} /> : null}
        </span>
        {memberNote ? <p className={styles.note}>{memberNote}</p> : null}
        {hiddenNotes.map((hidden) => (
          <p key={hidden.id} className={styles.note}>
            {intl.formatMessage({ id: 'playback.places.hiddenState' }, { name: hidden.name, status: hidden.status })}
          </p>
        ))}
        {isExplained ? (
          <p id={reasonId} className={styles.note}>
            {reason}
          </p>
        ) : null}
        {errors.map((error, index) => (
          <p key={index} className={styles.problem} role="alert">
            {error.kind === 'inUse'
              ? intl.formatMessage({ id: 'playback.places.inUse' })
              : [error.texts.message, error.texts.recovery].filter(Boolean).join(' ')}
          </p>
        ))}
      </div>
    </li>
  );
}
