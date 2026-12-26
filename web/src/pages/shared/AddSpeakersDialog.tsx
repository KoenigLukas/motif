import { useEffect, useMemo, useRef, useState } from 'react';
import { useIntl } from 'react-intl';
import { Heading } from 'react-aria-components';
import { type ApiResult, callApi, noClient, type Room, type Speaker } from '../../api';
import { useSession } from '../../session/SessionContext';
import {
  Alert,
  ErrorAlert,
  Button,
  DialogSurface,
  MemberPicker,
  SkeletonList,
  SpeakerConnectionBadge,
  type MemberPickerItem,
} from '../../components';
import dialogStyles from '../../components/ConfirmDialog.module.css';
import overlay from '../../components/Overlay.module.css';
import { type NormalizedApiError } from '../../errors';
import {
  memberFailureText,
  offeredSpeakers,
  type MembersChange,
  type MembersVariant,
} from './membersText';
import styles from './Members.module.css';
import { useLiveRead } from '../../hooks/useLiveRead';
import { useResource } from '../../hooks/useResource';

export interface AddSpeakersDialogProps<T> {
  readonly variant: MembersVariant;
  readonly itemId: string;
  readonly itemName: string;
  readonly memberIds: ReadonlySet<string>;
  /** Sends one change; the result is the full item as returned by the server (MB-4). */
  readonly save: (change: MembersChange) => Promise<ApiResult<T>>;
  /** Success: the dialog closes through the owner; `movedFrom` names the old room of exactly one move. */
  readonly onAdded: (item: T, added: readonly { name: string; fromRoom?: string }[]) => void;
  readonly onClose: () => void;
  /** The Close of the not-found alert (E5): the screen turns into "Page not found". */
  readonly onGone: () => void;
  /** The item (and the user's rights) changed under the dialog: the owner re-reads it. */
  readonly onRefused: (error: NormalizedApiError) => Promise<{ gone: boolean }>;
}

/**
 * The member picker dialog (CD4 MB-2 to MB-4, E3, E4, E6 to E8, E14), shared by rooms and speaker
 * groups. Mounted only while open, so every opening starts with its own reads of `listSpeakers`
 * (and `listRooms` for rooms).
 */
export function AddSpeakersDialog<T>({
  variant,
  itemId,
  itemName,
  memberIds,
  save,
  onAdded,
  onClose,
  onGone,
  onRefused,
}: AddSpeakersDialogProps<T>) {
  const intl = useIntl();
  const { api } = useSession();
  const [selected, setSelected] = useState<string[]>([]);
  const [isAdding, setIsAdding] = useState(false);
  const [failure, setFailure] = useState<ReturnType<typeof memberFailureText> | null>(null);
  const [gone, setGone] = useState(false);
  const [note, setNote] = useState<string | null>(null);

  const speakers = useResource<readonly Speaker[]>(async (signal) => {
    if (!api) {
      return noClient();
    }
    const result = await callApi(() => api.client.GET('/speakers', { signal }));
    return result.ok ? { ...result, data: result.data.items } : result;
  });
  const rooms = useResource<readonly Room[]>(async (signal) => {
    if (!api) {
      return noClient();
    }
    if (variant === 'speakerGroup') {
      return { ok: true, status: 200, data: [] };
    }
    const result = await callApi(() => api.client.GET('/rooms', { signal }));
    return result.ok ? { ...result, data: result.data.items } : result;
  });

  const refreshBoth = async () => {
    const [first, second] = await Promise.all([speakers.refresh(), rooms.refresh()]);
    return first.ok ? second : first;
  };
  // E14: speaker and room events re-read what the picker offers; the selection stays.
  useLiveRead({ resourceTypes: ['speaker', 'room'], read: refreshBoth });

  const offered = useMemo(
    () =>
      speakers.state.status === 'ready' && rooms.state.status === 'ready'
        ? offeredSpeakers(intl, variant, itemId, memberIds, speakers.state.data, rooms.state.data)
        : null,
    [intl, variant, itemId, memberIds, speakers.state, rooms.state],
  );

  // E14: keep the checked speakers that are still offered and say so when others dropped.
  const selectedRef = useRef(selected);
  useEffect(() => {
    selectedRef.current = selected;
  });
  useEffect(() => {
    if (!offered) {
      return;
    }
    const valid = new Set(
      offered.filter((entry) => entry.disabledReason === undefined).map((entry) => entry.speaker.id),
    );
    const current = selectedRef.current;
    const kept = current.filter((id) => valid.has(id));
    if (kept.length !== current.length) {
      const dropped = current.length - kept.length;
      setSelected(kept);
      setNote(intl.formatMessage({ id: 'components.members.noLongerOffered' }, { count: dropped }));
    }
  }, [offered, intl]);

  const items: MemberPickerItem[] = (offered ?? []).map((entry) => ({
    id: entry.speaker.id,
    name: entry.speaker.name,
    kind: 'speaker',
    searchText: entry.speaker.description ?? undefined,
    badge: <SpeakerConnectionBadge state={entry.speaker.online ? 'online' : 'offline'} />,
    secondary:
      entry.fromRoom !== undefined
        ? intl.formatMessage(
            {
              id:
                entry.disabledReason === undefined
                  ? 'components.members.nowInRoomMove'
                  : 'components.members.nowInRoom',
            },
            { room: entry.fromRoom, item: itemName },
          )
        : undefined,
    disabledReason: entry.disabledReason,
  }));

  const loadError =
    speakers.state.status === 'error'
      ? speakers.state.error
      : rooms.state.status === 'error'
        ? rooms.state.error
        : null;
  const retry = () => {
    speakers.retry();
    rooms.retry();
  };

  async function add() {
    if (isAdding || selected.length === 0 || !offered) {
      return;
    }
    const chosen = offered.filter((entry) => selected.includes(entry.speaker.id));
    setIsAdding(true);
    setFailure(null);
    const result = await save({ addSpeakerIds: selected });
    if (result.ok) {
      onAdded(
        result.data,
        chosen.map((entry) => ({ name: entry.speaker.name, fromRoom: entry.fromRoom })),
      );
      return;
    }
    const { error } = result;
    // Whatever the refusal, nothing changed (NFR-GRP-001): re-read the item, the speakers and rooms.
    const [reread] = await Promise.all([onRefused(error), refreshBoth()]);
    setIsAdding(false);
    if (error.code === 'not_found' && reread.gone) {
      setGone(true);
      return;
    }
    setFailure(memberFailureText(intl, error, itemName));
  }

  let body;
  if (gone) {
    body = (
      <Alert
        variant="danger"
        title={intl.formatMessage({ id: 'errors.notFound.message' })}
        body={intl.formatMessage({ id: 'components.members.goToRooms' })}
      />
    );
  } else if (loadError) {
    body = (
      <ErrorAlert error={loadError} onRetry={retry} />
    );
  } else if (offered === null) {
    body = (
      <SkeletonList statusText={intl.formatMessage({ id: 'components.members.loading' })} slowMessage={intl.formatMessage({ id: 'components.members.slow' })} rows={3} onRetry={retry} />
    );
  } else {
    body = (
      <>
        <MemberPicker
          label={intl.formatMessage({ id: 'components.members.pickerLabel' })}
          searchLabel={intl.formatMessage({ id: 'components.members.searchLabel' })}
          items={items}
          selectedIds={selected}
          onChange={(ids) => {
            setNote(null);
            setSelected(ids);
          }}
          emptyText={intl.formatMessage({ id: 'components.members.pickerEmpty' })}
          isDisabled={isAdding}
        />
        {note ? (
          <p role="status" className={styles.note}>
            {note}
          </p>
        ) : null}
        {failure ? (
          <Alert variant="danger" title={failure.title} body={failure.body} details={failure.details} />
        ) : null}
      </>
    );
  }

  const close = () => (gone ? onGone() : onClose());
  const nothingToAdd = gone || offered === null || items.length === 0;
  const chosenName = items.find((item) => item.id === selected[0])?.name;
  const addLabel = intl.formatMessage(
    isAdding
      ? { id: 'components.members.adding' }
      : selected.length === 0
        ? { id: 'components.members.addSpeakers' }
        : selected.length === 1 && chosenName !== undefined
          ? { id: 'components.members.addOne' }
          : selected.length === 1
            ? { id: 'components.members.addOneFallback' }
            : { id: 'components.members.addMany' },
    { name: chosenName, count: selected.length },
  );

  return (
    <DialogSurface
      isOpen
      variant="sheet"
      isDismissable={false}
      isKeyboardDismissDisabled={isAdding}
      onOpenChange={(open) => {
        if (!open && !isAdding) {
          close();
        }
      }}
    >
      <>
        <Heading slot="title" level={2} className={overlay.title}>
          {intl.formatMessage({ id: 'components.members.dialogTitle' }, { item: itemName })}
        </Heading>
        {body}
        <div className={dialogStyles.actions}>
          <Button type="button" variant="secondary" onPress={close} isDisabled={isAdding}>
            {intl.formatMessage({
              id: gone || (offered !== null && items.length === 0) ? 'common.action.close' : 'common.action.cancel',
            })}
          </Button>
          {gone || (offered !== null && items.length === 0) ? null : (
            <Button
              type="button"
              variant="primary"
              isPending={isAdding}
              isDisabled={nothingToAdd || selected.length === 0}
              onPress={() => void add()}
            >
              {addLabel}
            </Button>
          )}
        </div>
      </>
    </DialogSurface>
  );
}
