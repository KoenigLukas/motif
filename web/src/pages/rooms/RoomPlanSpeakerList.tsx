import { useId } from 'react';
import vhStyles from '../../components/visuallyHidden.module.css';
import { useIntl } from 'react-intl';
import type { SpeakerRef } from '../../api';
import { Link, SectionPane, SettingRow, SettingRows, SpeakerCabinet, type SettingRowProps } from '../../components';
import { usePlaceHue } from '../../theme';
import type { PlanPoint } from './planGeometry';
import { markWords, type PlanPlaybackMark } from './RoomPlanFloor';
import { positionShort, positionText } from './planUnits';
import styles from './RoomPlan.module.css';

export interface RoomPlanSpeakerListProps {
  readonly roomId: string;
  readonly roomName: string;
  /** Every member, in `members` order (RP-5). */
  readonly members: readonly SpeakerRef[];
  /** The positions of members on the plan, by speaker id. */
  readonly positions: ReadonlyMap<string, PlanPoint>;
  /** Playback marks per speaker id from `listSpeakers`. */
  readonly playback?: ReadonlyMap<string, PlanPlaybackMark>;
  /** The row menu of one speaker (Exact position, Clear position), where the caller may move it (RP-6). */
  readonly menuFor?: (member: SpeakerRef, position: PlanPoint | null) => SettingRowProps['menu'];
}

/**
 * "Speakers (3)" beside the plan (RP-5): every member with where it stands in words, so the drawing has a
 * text form, and for who may move it the row menu with the exact position and Clear.
 */
export function RoomPlanSpeakerList({
  roomId,
  roomName,
  members,
  positions,
  playback,
  menuFor,
}: RoomPlanSpeakerListProps) {
  const headingId = useId();
  const intl = useIntl();
  const hue = usePlaceHue(roomId);
  return (
    <SectionPane
      title={intl.formatMessage({ id: 'rooms.plan.speakersHeading' }, { count: members.length })}
      headingId={headingId}
    >
      {members.length === 0 ? (
        <p className={styles.muted}>
          {intl.formatMessage({ id: 'rooms.plan.noMembers' })}{' '}
          <Link variant="inline" href={`/rooms/${roomId}`}>
            {intl.formatMessage({ id: 'rooms.plan.goToRoom' }, { name: roomName })}
          </Link>
        </p>
      ) : (
        <SettingRows labelledBy={headingId}>
          {members.map((member) => {
            const position = positions.get(member.id) ?? null;
            const placed = position ? positionText(intl, position.x, position.y) : intl.formatMessage({ id: 'rooms.plan.notPlaced' });
            // The eye gets the short form and "Offline"; the lamp of the row shows the playing. A screen reader
            // gets the whole sentence and every word.
            const eye = intl.formatList(
              [
                position ? positionShort(intl, position.x, position.y) : placed,
                ...(member.online ? [] : [intl.formatMessage({ id: 'common.status.offline' })]),
              ],
              { type: 'unit', style: 'long' },
            );
            const heard = intl.formatList([placed, ...markWords(intl, member, playback?.get(member.id))], { type: 'unit', style: 'long' });
            return (
              <SettingRow
                key={member.id}
                lead={<SpeakerCabinet size="lg" hue={hue} />}
                title={member.name}
                note={
                  <>
                    <span aria-hidden="true">{eye}</span>
                    <span className={vhStyles.visuallyHidden}>{heard}</span>
                  </>
                }
                tone={member.online ? undefined : 'quiet'}
                to={`/speakers/${member.id}`}
                menu={menuFor?.(member, position)}
              />
            );
          })}
        </SettingRows>
      )}
    </SectionPane>
  );
}
