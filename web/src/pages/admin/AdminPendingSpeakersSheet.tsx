import { useRateLimitCountdown, type RateLimit } from '../../hooks/useTimers';
import { useRef, useState, type FormEvent } from 'react';
import { useIntl } from 'react-intl';
import { callApi, codePointLength, noClient, type PendingSpeaker, type Room, type Speaker } from '../../api';
import { useSession } from '../../session/SessionContext';
import {
  Alert,
  Button,
  DialogFoot,
  DialogHead,
  DialogSurface,
  FormAlert,
  KeyValueList,
  PasswordField,
  Select,
  Switch,
  TextField,
} from '../../components';
import { apiErrorTexts, type NormalizedApiError } from '../../errors';
import { useAdminResource } from './adminShared';
import { useLiveRead } from '../../hooks/useLiveRead';
import styles from './AdminPendingSpeakers.module.css';

const NO_ROOM = 'none';
const MAX_NAME = 100;

export interface AdoptSheetResult {
  /** The adopt call ended in a way that closes the sheet and informs the page. */
  readonly kind: 'adopted' | 'not_pending' | 'not_found' | 'forbidden';
  readonly speaker?: Speaker;
}

export interface AdminPendingSpeakersSheetProps {
  readonly target: PendingSpeaker;
  readonly serverControlFingerprint: string;
  /** The row left the list while the sheet is open (another administrator acted, AD-9). */
  readonly isGone: boolean;
  readonly onClose: () => void;
  readonly onResult: (result: AdoptSheetResult) => void;
}

interface AdoptErrors {
  code?: string;
  name?: string;
  room?: string;
}

/**
 * The adopt sheet (CD3 adopt-speaker AD-3 to AD-7). It is mounted only while open, so the code,
 * name and match check live in this component's state alone and are discarded on close, on
 * sign-out and on losing the administrator right (S3, Q3, Q8). Nothing here is logged or stored.
 */
export function AdminPendingSpeakersSheet({
  target,
  serverControlFingerprint,
  isGone,
  onClose,
  onResult,
}: AdminPendingSpeakersSheetProps) {
  const { api } = useSession();
  const intl = useIntl();
  const [matched, setMatched] = useState(false);
  const [code, setCode] = useState('');
  const [name, setName] = useState('');
  const [roomId, setRoomId] = useState(NO_ROOM);
  const [errors, setErrors] = useState<AdoptErrors>({});
  const [formError, setFormError] = useState<NormalizedApiError | null>(null);
  const [isAdopting, setIsAdopting] = useState(false);
  const [rateLimit, setRateLimit] = useState<RateLimit | null>(null);
  // E12: a one-second countdown; at 0 Adopt is enabled again and the notice goes.
  const secondsLeft = useRateLimitCountdown(rateLimit, () => {
    setRateLimit(null);
    setFormError(null);
  });
  const codeRef = useRef<HTMLInputElement>(null);
  const nameRef = useRef<HTMLInputElement>(null);

  const rooms = useAdminResource<readonly Room[]>(async (signal) => {
    if (!api) {
      return noClient();
    }
    const result = await callApi(() => api.client.GET('/rooms', { signal }));
    return result.ok ? { ...result, data: result.data.items } : result;
  });
  useLiveRead({ resourceTypes: ['room'], read: rooms.refresh });
  const roomOptions = [
    { id: NO_ROOM, label: intl.formatMessage({ id: 'speakers.list.noRoom' }) },
    ...(rooms.data ?? []).map((room) => ({ id: room.id, label: room.name })),
  ];

  const isBlocked = isGone || rateLimit !== null;

  async function submit(event?: FormEvent) {
    event?.preventDefault();
    if (!api || isAdopting || isBlocked || !matched) {
      return;
    }
    const trimmedName = name.trim();
    const trimmedCode = code.trim();
    const local: AdoptErrors = {};
    if (trimmedCode === '') {
      local.code = intl.formatMessage({ id: 'admin.pending.codeEmpty' });
    }
    if (trimmedName === '') {
      local.name = intl.formatMessage({ id: 'admin.pending.nameEmpty' });
    } else if (codePointLength(trimmedName) > MAX_NAME) {
      local.name = intl.formatMessage({ id: 'admin.pending.nameTooLong' }, { max: MAX_NAME });
    }
    setFormError(null);
    if (local.code || local.name) {
      setErrors(local);
      (local.code ? codeRef : nameRef).current?.focus();
      return;
    }
    setErrors({});
    setIsAdopting(true);
    const result = await callApi(() =>
      api.client.POST('/pending-speakers/{speakerId}/adopt', {
        params: { path: { speakerId: target.id } },
        body: {
          pairingCode: trimmedCode,
          name: trimmedName,
          ...(roomId === NO_ROOM ? {} : { roomId }),
        },
      }),
    );
    setIsAdopting(false);
    if (result.ok) {
      onResult({ kind: 'adopted', speaker: result.data });
      return;
    }
    const failure = result.error;
    switch (failure.code) {
      case 'pairing_code_invalid':
        setErrors({ code: intl.formatMessage({ id: 'admin.pending.codeInvalid' }) });
        codeRef.current?.focus();
        return;
      case 'name_taken':
        setErrors({ name: intl.formatMessage({ id: 'admin.pending.nameTaken' }, { name: trimmedName }) });
        nameRef.current?.focus();
        return;
      case 'speaker_not_pending':
        onResult({ kind: 'not_pending' });
        return;
      case 'not_found':
        onResult({ kind: 'not_found' });
        return;
      case 'forbidden':
        onResult({ kind: 'forbidden' });
        return;
      case 'rate_limited':
      case 'throttled': {
        const seconds = failure.details?.retryAfterSeconds ?? 60;
        setFormError(failure);
        const setAt = Date.now();
        setRateLimit({ until: setAt + seconds * 1000, setAt });
        return;
      }
      case 'validation_failed': {
        const fields = failure.details?.fields ?? [];
        const mapped: AdoptErrors = {};
        for (const field of fields) {
          if (field.field === '/name') {
            mapped.name = field.problem === 'too_long' ? intl.formatMessage({ id: 'admin.pending.nameTooLong' }, { max: MAX_NAME }) : intl.formatMessage({ id: 'admin.pending.nameEmpty' });
          } else if (field.field === '/roomId') {
            mapped.room = intl.formatMessage({ id: 'admin.pending.roomGone' });
          } else if (field.field === '/pairingCode') {
            mapped.code = intl.formatMessage({ id: 'admin.pending.codeEmpty' });
          }
        }
        if (mapped.code || mapped.name || mapped.room) {
          setErrors(mapped);
          if (mapped.room) {
            setRoomId(NO_ROOM);
            void rooms.reload(true);
          }
          (mapped.code ? codeRef : mapped.name ? nameRef : null)?.current?.focus();
          return;
        }
        setFormError(failure);
        return;
      }
      default:
        // Network and server failures: the sheet and its input stay (FR-APP-006).
        setFormError(failure);
    }
  }

  const title = intl.formatMessage({ id: 'admin.pending.sheetTitle' }, { name: target.placeholderName });
  return (
    <DialogSurface
      isOpen
      variant="sheet"
      isDismissable={false}
      isKeyboardDismissDisabled={isAdopting}
      onOpenChange={(open) => {
        if (!open && !isAdopting) {
          onClose();
        }
      }}
      aria-label={title}
      surfaceClassName={styles.surface}
    >
      <>
        <DialogHead title={title} onClose={isGone ? undefined : onClose} isCloseDisabled={isAdopting} />
        {isGone ? (
          <Alert variant="danger" title={intl.formatMessage({ id: 'admin.pending.notPending' })} />
        ) : null}
        {formError ? (
          <FormAlert
            count={1}
            body={
              formError.code === 'rate_limited' || formError.code === 'throttled'
                ? secondsLeft < 120
                  ? intl.formatMessage(
                      { id: 'admin.pending.tooManySeconds' },
                      { count: secondsLeft },
                    )
                  : intl.formatMessage(
                      { id: 'admin.pending.tooManyMinutes' },
                      { count: Math.ceil(secondsLeft / 60) },
                    )
                : [apiErrorTexts(intl, formError).message, apiErrorTexts(intl, formError).recovery].filter(Boolean).join(' ')
            }
            details={apiErrorTexts(intl, formError).detailsText ?? undefined}
          />
        ) : null}
        <form className={styles.form} onSubmit={(event) => void submit(event)} noValidate>
          <section className={styles.section} aria-label={intl.formatMessage({ id: 'admin.pending.compareLabel' })}>
            {/* The two keys differ from each other: each is compared with the speaker, never with the other one (ADR 0015). */}
            <p className={styles.hint}>{intl.formatMessage({ id: 'admin.pending.compareHow' })}</p>
            <KeyValueList
              stack
              className={styles.keys}
              items={[
                {
                  label: intl.formatMessage({ id: 'admin.pending.speakerKey' }),
                  fingerprint: target.nodeIdentity,
                  copyLabel: intl.formatMessage({ id: 'admin.pending.copySpeakerKey' }),
                },
                {
                  label: intl.formatMessage({ id: 'admin.pending.keyTitle' }),
                  fingerprint: serverControlFingerprint,
                  copyLabel: intl.formatMessage({ id: 'admin.pending.copyServerKey' }),
                },
              ]}
            />
            <Switch
              label={intl.formatMessage({ id: 'admin.pending.bothMatch' })}
              isSelected={matched}
              onChange={setMatched}
              className={styles.match}
            />
            <p className={styles.hint}>{intl.formatMessage({ id: 'admin.pending.mismatchHint' })}</p>
          </section>
          {target.pairingCodeExpiresAt === null ? (
            <p className={styles.hint}>{intl.formatMessage({ id: 'admin.pending.codeNotShown' })}</p>
          ) : null}
          <PasswordField
            ref={codeRef}
            label={intl.formatMessage({ id: 'admin.pending.codeLabel' })}
            toggleLabel={intl.formatMessage({ id: 'admin.pending.showCode' })}
            help={intl.formatMessage({ id: 'admin.pending.codeHelp' })}
            value={code}
            onChange={(value) => {
              setCode(value);
              setErrors((previous) => ({ ...previous, code: undefined }));
            }}
            error={errors.code}
            autoComplete="off"
            autoCapitalize="off"
            spellCheck="false"
          />
          <TextField
            ref={nameRef}
            label={intl.formatMessage({ id: 'common.field.name' })}
            value={name}
            onChange={(value) => {
              setName(value);
              setErrors((previous) => ({ ...previous, name: undefined }));
            }}
            error={errors.name}
            autoComplete="off"
          />
          {rooms.error ? (
            <Alert variant="warning" title={intl.formatMessage({ id: 'admin.pending.roomsFailed' })} />
          ) : null}
          <Select
            label={intl.formatMessage({ id: 'speakers.room.label' })}
            options={roomOptions}
            value={roomId}
            onChange={(value) => {
              setRoomId(value);
              setErrors((previous) => ({ ...previous, room: undefined }));
            }}
            isDisabled={rooms.isLoading}
            disabledReason={rooms.isLoading ? intl.formatMessage({ id: 'speakers.room.loading' }) : undefined}
            error={errors.room}
          />
          <DialogFoot>
            {matched ? null : <p className={styles.reason}>{intl.formatMessage({ id: 'admin.pending.gate' })}</p>}
            <Button type="button" variant="secondary" onPress={onClose} isDisabled={isAdopting}>
              {intl.formatMessage({ id: isGone ? 'common.action.close' : 'common.action.cancel' })}
            </Button>
            <Button type="submit" variant="primary" isPending={isAdopting} isDisabled={!matched || isBlocked}>
              {intl.formatMessage({ id: isAdopting ? 'admin.pending.adding' : 'admin.pending.addSpeaker' })}
            </Button>
          </DialogFoot>
        </form>
      </>
    </DialogSurface>
  );
}
