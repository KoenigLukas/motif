import { useEffect, useId, useRef, useState, type FocusEvent, type KeyboardEvent, type ReactNode } from 'react';
import { useIntl, type IntlShape } from 'react-intl';
import { callApi, noClient, type Speaker, type SpeakerOutputs } from '../../api';
import { useSession } from '../../session/SessionContext';
import { Alert, Segments, Select, SettingRow, useToast } from '../../components';
import { apiErrorTexts, type NormalizedApiError } from '../../errors';
import { useLiveRead } from '../../hooks/useLiveRead';
import { useResource } from '../../hooks/useResource';
import { useLateNotice } from '../shared/useLateNotice';
import { lateTitle } from './lateTitle';
import styles from './SpeakerDetail.module.css';

export interface SpeakerOutputRowProps {
  readonly speaker: Speaker;
  readonly onGone: () => void;
  /** Re-read the speaker (after a refusal that shows its state changed). */
  readonly onReload: () => void;
}

interface Problem {
  readonly title: string;
  readonly body?: string;
}

/** The design texts of E6, E8, E9, E11 (names the speaker); everything else is the catalogue text. */
function problemOf(intl: IntlShape, error: NormalizedApiError, name: string): Problem {
  switch (error.code) {
    case 'node_refused':
      return {
        title: intl.formatMessage({ id: 'speakers.output.refused' }, { name }),
        body: intl.formatMessage({ id: 'speakers.output.refusedBody' }),
      };
    case 'node_timeout':
      return {
        title: intl.formatMessage({ id: 'speakers.output.timeout' }, { name }),
        body: intl.formatMessage({ id: 'speakers.output.timeoutBody' }),
      };
    case 'speaker_offline':
      return {
        title: intl.formatMessage({ id: 'speakers.savedVolume.offlineTitle' }, { name }),
        body: intl.formatMessage({ id: 'speakers.savedVolume.offlineBody' }),
      };
    default:
      return {
        title: apiErrorTexts(intl, error).message,
        body: error.kind !== 'network' ? (apiErrorTexts(intl, error).recovery ?? undefined) : undefined,
      };
  }
}

/** Up to this many outputs are shown as segments, more in a select. */
const SEGMENT_MAX = 3;

const ARROW_STEP: Readonly<Record<string, number>> = { ArrowLeft: -1, ArrowUp: -1, ArrowRight: 1, ArrowDown: 1 };

/**
 * A radio group chooses at every arrow key; here that would switch the real speaker through every output on the
 * way. The arrows only move the focus, and Enter chooses like Space and a press.
 */
function moveOnly(event: KeyboardEvent<HTMLDivElement>) {
  const step = ARROW_STEP[event.key];
  const { target } = event;
  if ((step === undefined && event.key !== 'Enter') || !(target instanceof HTMLInputElement)) {
    return;
  }
  event.preventDefault();
  event.stopPropagation();
  if (step === undefined) {
    target.click();
    return;
  }
  const radios = [...event.currentTarget.querySelectorAll<HTMLInputElement>('input[type="radio"]:not(:disabled)')];
  radios[(radios.indexOf(target) + step + radios.length) % radios.length]?.focus();
}

/**
 * The row "Output" (CD3 SK-16 to SK-19): the audio outputs the node offers. Manage chooses one, applied at
 * once (Q2), in segments or, from four outputs, in a select; Use alone sees the selected label as text. The
 * list loads on its own because the call asks the node. While the control has focus (open or in use), a live
 * re-read waits until it leaves. An answer after the user has left the page is told as a toast.
 */
export function SpeakerOutputRow({ speaker, onGone, onReload }: SpeakerOutputRowProps) {
  const { api, refreshMe } = useSession();
  const intl = useIntl();
  const { addToast } = useToast();
  const late = useLateNotice();
  const reasonId = useId();
  const [isSaving, setIsSaving] = useState(false);
  const [problem, setProblem] = useState<Problem | null>(null);
  const [frozen, setFrozen] = useState<SpeakerOutputs | null>(null);
  const onlineRef = useRef(speaker.online);
  const wasOnline = useRef(speaker.online);
  /** The newest list: the rendered one, or a re-read that resolved before its render (BUG-075). */
  const newestRef = useRef<SpeakerOutputs | null>(null);

  useEffect(() => {
    onlineRef.current = speaker.online;
  });

  const resource = useResource<SpeakerOutputs>(async (signal) => {
    // An offline speaker is not asked (SK-18); the section shows its own text meanwhile.
    if (!api || !onlineRef.current) {
      return noClient();
    }
    return callApi(() =>
      api.client.GET('/speakers/{speakerId}/outputs', {
        params: { path: { speakerId: speaker.id } },
        signal,
      }),
    );
  });
  const { state } = resource;

  const live = useLiveRead({
    resourceTypes: ['speaker', 'playbackSession'],
    match: (event) =>
      event.resourceType !== 'speaker' ||
      event.resourceId === undefined ||
      event.resourceId === speaker.id,
    read: async () =>
      onlineRef.current ? resource.refresh() : { ok: true as const, data: null, status: 200 },
    onNotFound: onGone,
  });

  // A speaker that came back online is asked again (SK-18).
  useEffect(() => {
    if (speaker.online && !wasOnline.current) {
      resource.retry();
    }
    wasOnline.current = speaker.online;
    // eslint-disable-next-line react-hooks/exhaustive-deps -- only the connection state matters
  }, [speaker.online]);

  useEffect(() => {
    if (state.status === 'error' && state.error.code === 'not_found') {
      onGone();
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps -- onGone only sets state
  }, [state]);

  async function choose(outputId: string) {
    if (!api || isSaving || outputId === shownData?.selectedOutputId) {
      return;
    }
    setIsSaving(true);
    setProblem(null);
    const result = await callApi(() =>
      api.client.PUT('/speakers/{speakerId}/outputs', {
        params: { path: { speakerId: speaker.id } },
        body: { outputId },
      }),
    );
    setIsSaving(false);
    if (result.ok) {
      setFrozen(null);
      resource.setData(result.data);
      const label = result.data.outputs.find((o) => o.id === result.data.selectedOutputId)?.label;
      addToast({
        variant: 'success',
        title: intl.formatMessage(
          { id: 'speakers.output.toastSet' },
          {
            name: speaker.name,
            label: label ?? intl.formatMessage({ id: 'speakers.output.chosenOutput' }),
          },
        ),
      });
      return;
    }
    const { error } = result;
    if (error.code === 'not_found') {
      onGone();
      return;
    }
    const shown = problemOf(intl, error, speaker.name);
    if (late.isHere()) {
      setProblem(shown);
    } else {
      late.tell({
        variant: 'danger',
        title: lateTitle(intl, speaker.name, shown.title),
        ...(shown.body ? { body: shown.body } : {}),
      });
    }
    if (error.code === 'output_unknown') {
      // The list changed since it was read: show the fresh one (E9).
      setFrozen(null);
      const reread = await resource.refresh();
      if (reread.ok && !reread.superseded) {
        // Focus may come back before the fresh list renders; it must freeze this list, not the old.
        newestRef.current = reread.data;
      }
      // A focus event while the re-read was in flight (React Aria returns focus to the button after
      // the list closes) froze the old list again; the fresh list replaces it.
      setFrozen((current) =>
        current !== null && reread.ok && !reread.superseded ? reread.data : null,
      );
    } else if (error.code === 'speaker_not_idle' || error.code === 'speaker_offline') {
      onReload();
    } else if (error.code === 'forbidden') {
      void refreshMe();
      onReload();
    }
  }

  const data = state.status === 'ready' ? state.data : null;
  const shownData = frozen ?? data;
  const canManage = speaker.rights.manage;

  useEffect(() => {
    newestRef.current = data;
  }, [data]);

  function holdFocus() {
    // The newest list, not this render's: React Aria returns focus to the button one frame after
    // the list closes, which can land after a re-read resolved and before it rendered (BUG-075).
    const newest = newestRef.current ?? data;
    if (newest && frozen === null) {
      setFrozen(newest);
    }
  }
  function releaseFocus(event: FocusEvent<HTMLDivElement>) {
    const next = event.relatedTarget;
    if (
      next instanceof Element &&
      (event.currentTarget.contains(next) || next.closest('[role="listbox"]'))
    ) {
      return;
    }
    setFrozen(null);
  }

  const title = intl.formatMessage({ id: 'speakers.output.label' });
  let note: ReactNode = null;
  let end: ReactNode = null;
  let below: ReactNode = null;
  if (!speaker.online) {
    // The page says Offline already and re-reads when the speaker is back: a quiet line, no alert.
    note = intl.formatMessage({ id: 'speakers.output.offlineWarning' });
  } else if (state.status === 'loading') {
    note = <span role="status">{intl.formatMessage({ id: 'speakers.output.loading' })}</span>;
  } else if (!shownData) {
    const shown = state.status === 'error' ? problemOf(intl, state.error, speaker.name) : null;
    below = shown ? (
      <Alert
        variant="danger"
        title={shown.title}
        body={shown.body}
        action={{ label: intl.formatMessage({ id: 'common.action.retry' }), onPress: resource.retry }}
      />
    ) : null;
  } else {
    const selected = shownData.outputs.find((o) => o.id === shownData.selectedOutputId);
    const failure = live.failure ? problemOf(intl, live.failure, speaker.name) : null;
    const notIdle = speaker.playback.state !== 'idle';
    if (problem || failure) {
      below = (
        <Alert
          variant="danger"
          title={(problem ?? failure)!.title}
          body={(problem ?? failure)!.body}
          action={
            problem ? undefined : live.retry ? { label: intl.formatMessage({ id: 'common.action.retry' }), onPress: live.retry } : undefined
          }
          onDismiss={problem ? () => setProblem(null) : undefined}
        />
      );
    }
    if (shownData.outputs.length === 0) {
      note = intl.formatMessage({ id: 'speakers.output.none' });
    } else if (!canManage) {
      end = selected ? selected.label : intl.formatMessage({ id: 'speakers.output.noneSelected' });
    } else {
      const asSegments = shownData.outputs.length <= SEGMENT_MAX;
      // The select tells its own reason; the segments are told it by the line under the title.
      note = notIdle && asSegments ? (
        <span id={reasonId}>{intl.formatMessage({ id: 'speakers.output.notIdle' })}</span>
      ) : isSaving ? (
        <span role="status">{intl.formatMessage({ id: 'speakers.output.saving' })}</span>
      ) : shownData.selectedOutputId === null ? (
        intl.formatMessage({ id: 'speakers.output.placeholder' })
      ) : null;
      // A press while a request runs is ignored (`choose`); the control stays enabled, so the focus stays on it.
      end = (
        <div
          aria-busy={isSaving}
          onFocus={holdFocus}
          onBlur={releaseFocus}
          onKeyDownCapture={asSegments ? moveOnly : undefined}
          className={styles.outputControl}
        >
          {asSegments ? (
            <Segments
              wraps
              label={title}
              value={shownData.selectedOutputId ?? ''}
              options={shownData.outputs.map(({ id, label }) => ({ value: id, label }))}
              onChange={(value) => void choose(value)}
              isDisabled={notIdle}
              {...(notIdle ? { describedBy: reasonId } : {})}
            />
          ) : (
            <Select
              label={title}
              isLabelHidden
              options={shownData.outputs}
              value={shownData.selectedOutputId}
              placeholder={intl.formatMessage({ id: 'speakers.output.placeholder' })}
              onChange={(value) => void choose(value)}
              isDisabled={notIdle || isSaving}
              disabledReason={notIdle ? intl.formatMessage({ id: 'speakers.output.notIdle' }) : undefined}
            />
          )}
        </div>
      );
    }
  }

  return <SettingRow title={title} note={note} end={end} below={below} tone={speaker.online ? undefined : 'quiet'} />;
}
