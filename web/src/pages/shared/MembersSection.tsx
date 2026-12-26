import { useId, useMemo, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { useIntl } from 'react-intl';
import {
  type ApiResult,
  callApi,
  noClient,
  type PlaybackSession,
  type PlaybackSummary,
  type SessionMember,
  type Speaker,
  type SpeakerRef,
} from '../../api';
import { Alert, Button, SectionPane, SettingRow, SettingRows, SpeakerCabinet, StateScene, useToast, VolumeSlider } from '../../components';
import { apiErrorTexts, type NormalizedApiError } from '../../errors';
import { mainHeading, useFocusHelpers } from '../../hooks/useFocusHelpers';
import { useLiveRead } from '../../hooks/useLiveRead';
import { useResource, type RefreshResult } from '../../hooks/useResource';
import { Icon, TrashIcon, VolumeIcon } from '../../icons';
import { useSession } from '../../session/SessionContext';
import { usePlaceHue } from '../../theme';
import { useMemberVolume, type SessionVolumeContext } from '../playback/SessionVolume';
import { useUnconfirmed } from '../playback/SessionVolumeWarnings';
import { levelLabel, outputLine } from '../playback/volumeText';
import { AddSpeakersDialog } from './AddSpeakersDialog';
import { MemberRemoveDialog } from './MemberRemoveDialog';
import { addedToastTitle, isTargetPlaying, playingReason, type MembersChange, type MembersVariant } from './membersText';
import vhStyles from '../../components/visuallyHidden.module.css';
import styles from './MembersSection.module.css';

/** What the section needs of a room or a speaker group. */
export interface MembersItem {
  readonly id: string;
  readonly name: string;
  readonly members: readonly SpeakerRef[];
  readonly playback: PlaybackSummary;
}

export interface MembersSectionProps<T extends MembersItem> {
  readonly variant: MembersVariant;
  readonly item: T;
  /** `rights.manage` on the room or group: Add speakers and Remove are removed without it (MB-1, RM-12). */
  readonly canManage: boolean;
  /** `changeRoomMembers` or `updateSpeakerGroup` with only the member lists of the change. */
  readonly save: (change: MembersChange) => Promise<ApiResult<T>>;
  /** The server-confirmed item returned by `save`: the owner shows it (the full member list, MB-4). */
  readonly onSaved: (item: T) => void;
  /** Silent re-read of the item (after a refusal, so the controls follow the truth). */
  readonly reloadItem: () => Promise<RefreshResult<unknown>>;
  /** The item is gone (404): the owner turns the page into "Page not found". */
  readonly onGone: () => void;
}

const REASON_ID = 'members-playing-reason';

/** The level of one speaker in what it plays now. What a change had to say goes to `noticePlace`, over the whole row. */
function MemberLevel({
  member,
  session,
  noticePlace,
}: {
  readonly member: SessionMember;
  readonly session: PlaybackSession;
  readonly noticePlace: HTMLElement | null;
}) {
  const intl = useIntl();
  const { shellReads } = useSession();
  const noteId = useId();
  // The server's answer shows at once, until the shell's next read brings the session again.
  const [answer, setAnswer] = useState<{ readonly to: PlaybackSession; readonly session: PlaybackSession } | null>(null);
  const shown = answer?.to === session ? answer.session : session;
  const refresh = () => void shellReads.sessions();
  const context: SessionVolumeContext = {
    session: shown,
    setSession: (next) => {
      setAnswer({ to: session, session: next });
      refresh();
    },
    refresh,
    markGone: refresh,
  };
  const current = shown.members.find(({ speaker }) => speaker.id === member.speaker.id) ?? member;
  const { draft, problem, dismissProblem, removed, disabledReason } = useMemberVolume(current, context);
  const isUnconfirmed = useUnconfirmed(shown.id, shown.incarnation, member.speaker.id);
  const { masterVolume: master } = shown;
  const output = outputLine(intl, current.outputVolume, { unconfirmed: isUnconfirmed, ...(master === undefined ? {} : { master }) });
  return (
    <>
      {removed ? null : (
        <div {...draft.inputProps} className={styles.level}>
          <VolumeSlider
            label={levelLabel(intl, member.speaker.name)}
            icon={<VolumeIcon aria-hidden="true" />}
            value={disabledReason ? current.individualVolume : draft.value}
            onChange={draft.onChange}
            onChangeEnd={draft.onChangeEnd}
            isDisabled={disabledReason !== null}
            disabledReason={disabledReason ?? undefined}
            isSaving={draft.isSaving}
            savingText={draft.savingText}
            descriptionId={noteId}
          />
          {/* What comes out (FR-AUDIO-010) is seen only when it is not sure; the volume of the place shows the rest. */}
          <p id={noteId} className={isUnconfirmed ? styles.unconfirmed : vhStyles.visuallyHidden}>
            {output}
          </p>
        </div>
      )}
      {problem && noticePlace
        ? createPortal(<Alert variant={problem.variant} title={problem.title} onDismiss={dismissProblem} />, noticePlace)
        : null}
    </>
  );
}

/** One speaker: its page, its level while it plays, and Remove in its menu. The row stays the same while music comes and goes. */
function PlaceMemberRow({
  member,
  itemName,
  hue,
  session,
  canUse,
  canRemove,
  blockedReason,
  onRemove,
}: {
  readonly member: SpeakerRef;
  readonly itemName: string;
  /** The colour of the room or group. */
  readonly hue: number | null;
  /** The playback this speaker takes part in, when this user may see it. */
  readonly session: PlaybackSession | undefined;
  readonly canUse: boolean;
  readonly canRemove: boolean;
  readonly blockedReason: string | undefined;
  readonly onRemove: () => void;
}) {
  const intl = useIntl();
  const [noticePlace, setNoticePlace] = useState<HTMLElement | null>(null);
  const part = session?.members.find(({ speaker }) => speaker.id === member.id);
  const hasLevel = session !== undefined && part !== undefined && canUse && member.online;
  return (
    <SettingRow
      lead={<SpeakerCabinet size="lg" hue={hue} />}
      title={member.name}
      note={member.online ? undefined : intl.formatMessage({ id: 'common.status.offline' })}
      tone={member.online ? undefined : 'quiet'}
      to={`/speakers/${member.id}`}
      className={styles.member}
      end={hasLevel ? <MemberLevel key={session.id} member={part} session={session} noticePlace={noticePlace} /> : undefined}
      menu={
        canRemove
          ? {
              label: intl.formatMessage({ id: 'rooms.detail.speakerMenu' }, { name: member.name }),
              triggerProps: { 'data-member-menu': member.id },
              items: [
                {
                  id: 'remove',
                  label: intl.formatMessage({ id: 'components.members.removeAria' }, { speaker: member.name, item: itemName }),
                  icon: <TrashIcon size="sm" aria-hidden="true" />,
                  destructive: true,
                  ...(blockedReason ? { isDisabled: true, description: blockedReason } : {}),
                },
              ],
              onAction: onRemove,
            }
          : undefined
      }
      below={hasLevel ? <div ref={setNoticePlace} className={styles.notice} /> : undefined}
    />
  );
}

/**
 * Members of a room or a speaker group (CD4 "Members", MB-1 to MB-7): a row per speaker with its
 * level and Remove, the Add speakers picker and the Remove confirmation. One design, two variants; the owner
 * passes the variant and the save function.
 */
export function MembersSection<T extends MembersItem>({
  variant,
  item,
  canManage,
  save,
  onSaved,
  reloadItem,
  onGone,
}: MembersSectionProps<T>) {
  const { api, refreshMe, sessions } = useSession();
  const intl = useIntl();
  const { addToast } = useToast();
  const addButtonRef = useRef<HTMLButtonElement>(null);
  const [isAdding, setIsAdding] = useState(false);
  const [removing, setRemoving] = useState<SpeakerRef | null>(null);

  const [showsReason, setShowsReason] = useState(false);

  // MB-1: SpeakerRef has no rights, so the speakers are read beside the item; the levels and the
  // Remove menus appear when the read answers.
  const speakers = useResource<readonly Speaker[]>(async (signal) => {
    if (!api) {
      return noClient();
    }
    const result = await callApi(() => api.client.GET('/speakers', { signal }));
    return result.ok ? { ...result, data: result.data.items } : result;
  });
  const refreshSpeakers = speakers.refresh;
  useLiveRead({ resourceTypes: ['speaker', 'room', 'rights'], read: refreshSpeakers });

  const rightsOf = useMemo(
    () => new Map(speakers.state.status === 'ready' ? speakers.state.data.map(({ id, rights }) => [id, rights]) : []),
    [speakers.state],
  );
  const memberIds = useMemo(() => new Set(item.members.map((m) => m.id)), [item.members]);

  const reason = isTargetPlaying(variant, item.id, item.playback) ? playingReason(intl, item.name) : undefined;

  const refused = async (error: NormalizedApiError): Promise<{ gone: boolean }> => {
    if (error.kind !== 'network' && error.code === 'forbidden') {
      void refreshMe();
    }
    const [reread] = await Promise.all([reloadItem(), refreshSpeakers()]);
    return { gone: !reread.ok && reread.error.code === 'not_found' };
  };

  const { focusSoon, focusAfterDialog } = useFocusHelpers();
  const focusAdd = () => focusSoon(() => addButtonRef.current ?? mainHeading());
  const add = (isFirst: boolean) => (
    <Button
      ref={addButtonRef}
      variant="onPane"
      aria-label={intl.formatMessage({ id: 'components.members.addSpeakers' })}
      aria-disabled={reason ? true : undefined}
      aria-describedby={reason ? REASON_ID : undefined}
      onPress={() => (reason ? setShowsReason(true) : setIsAdding(true))}
    >
      <Icon size="sm"><path d="M5 12h14M12 5v14" /></Icon>
      {intl.formatMessage({ id: isFirst ? 'components.members.addSpeakers' : 'common.action.add' })}
    </Button>
  );
  const hue = usePlaceHue(item.id);
  const isEmpty = item.members.length === 0;
  // Asked again with the next playback.
  if (!reason && showsReason) setShowsReason(false);

  return (
    <SectionPane
      title={intl.formatMessage({ id: 'playback.session.members' })}
      headingId="members-heading"
      tool={canManage && !isEmpty ? add(false) : undefined}
    >
      {/* Why Add rests: always told with the button, seen once it is pressed. */}
      {canManage && reason ? (
        <p id={REASON_ID} role="status" className={showsReason ? styles.reason : vhStyles.visuallyHidden}>
          {reason}
        </p>
      ) : null}
      {canManage && speakers.state.status === 'loading' ? (
        <p role="status" className={vhStyles.visuallyHidden}>
          {intl.formatMessage({ id: 'components.members.loading' })}
        </p>
      ) : null}
      {canManage && speakers.state.status === 'error' ? (
        <Alert
          variant="danger"
          title={apiErrorTexts(intl, speakers.state.error).message}
          body={apiErrorTexts(intl, speakers.state.error).recovery ?? undefined}
          action={{ label: intl.formatMessage({ id: 'common.action.retry' }), onPress: speakers.retry }}
        />
      ) : null}
      {isEmpty ? (
        <StateScene
          art="tiles"
          size="pane"
          title={intl.formatMessage({
            id: variant === 'room' ? 'components.members.emptyRoom' : 'components.members.emptyGroup',
          })}
          action={canManage ? add(true) : undefined}
        />
      ) : (
        <SettingRows labelledBy="members-heading">
          {item.members.map((member) => (
            <PlaceMemberRow
              key={member.id}
              member={member}
              itemName={item.name}
              hue={hue}
              session={sessions.find(({ members }) => members.some(({ speaker }) => speaker.id === member.id))}
              canUse={rightsOf.get(member.id)?.use ?? false}
              canRemove={canManage && (rightsOf.get(member.id)?.manage ?? false)}
              blockedReason={reason}
              onRemove={() => setRemoving(member)}
            />
          ))}
        </SettingRows>
      )}
      {isAdding ? (
        <AddSpeakersDialog
          variant={variant}
          itemId={item.id}
          itemName={item.name}
          memberIds={memberIds}
          save={save}
          onRefused={refused}
          onClose={() => {
            setIsAdding(false);
            focusAdd();
          }}
          onGone={() => {
            setIsAdding(false);
            onGone();
          }}
          onAdded={(saved, added) => {
            onSaved(saved);
            setIsAdding(false);
            addToast({ variant: 'success', title: addedToastTitle(intl, added, item.name) });
            focusAfterDialog(() => addButtonRef.current);
          }}
        />
      ) : null}
      {removing ? (
        <MemberRemoveDialog
          variant={variant}
          itemName={item.name}
          speaker={removing}
          save={save}
          onRefused={refused}
          onClose={() => {
            const { id } = removing;
            setRemoving(null);
            focusSoon(() => document.querySelector<HTMLElement>(`[data-member-menu="${id}"]`) ?? mainHeading());
          }}
          onGone={() => {
            setRemoving(null);
            onGone();
          }}
          onRemoved={(saved) => {
            onSaved(saved);
            addToast({ variant: 'success', title: intl.formatMessage(
                { id: 'components.members.removedToast' },
                { speaker: removing.name, item: item.name },
              ),
            });
            setRemoving(null);
            focusAdd();
          }}
        />
      ) : null}
    </SectionPane>
  );
}
