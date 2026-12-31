import { useEffect, useRef, useState } from 'react';
import { useIntl, type IntlShape } from 'react-intl';
import { callApi, type ApiResult, type Room, type RoomPlan } from '../../api';
import { useSession } from '../../session/SessionContext';
import { Button, ConfirmDialog, TextField } from '../../components';
import { useFocusRequest } from '../../hooks/useFocusRequest';
import type { NormalizedApiError } from '../../errors';
import { blockedAlertFor, dialogError } from '../shared/errorText';
import type { RefreshResult } from '../../hooks/useResource';
import {
  PLAN_MAX_CM,
  PLAN_MIN_CM,
  formatMetres,
  nameList,
  parseSizeMetres,
  sizeText,
  type MetresParse,
} from './planUnits';
import styles from './House.module.css';
import fieldStyles from '../shared/DialogFields.module.css';

interface SizeErrors {
  width?: string;
  height?: string;
}

/** "From 0.01 m to 100 m": the limits in metres for a message's placeholders. */
function rangeValues(intl: IntlShape) {
  return { min: formatMetres(intl, PLAN_MIN_CM), max: formatMetres(intl, PLAN_MAX_CM) };
}

function rangeText(intl: IntlShape): string {
  return intl.formatMessage({ id: 'rooms.plan.size.range' }, rangeValues(intl));
}

function sizeProblemText(
  intl: IntlShape,
  side: 'width' | 'height',
  problem: Exclude<MetresParse, { ok: true }>['problem'],
) {
  if (problem === 'empty') {
    return intl.formatMessage({ id: side === 'width' ? 'rooms.plan.size.enterWidth' : 'rooms.plan.size.enterDepth' });
  }
  if (problem === 'not_a_number') {
    return intl.formatMessage({ id: 'rooms.plan.notANumber' }, { example: formatMetres(intl, 450) });
  }
  return rangeText(intl);
}

export interface RoomPlanSizeDialogProps {
  readonly room: Room;
  /** The plan as the screen holds it; null creates one. */
  readonly plan: RoomPlan | null;
  readonly isOpen: boolean;
  /** The room is gone (404): the dialog stays with a not-found alert and "Close". */
  readonly isGone: boolean;
  readonly onClose: () => void;
  /** The server-confirmed plan, whether it was created, and how many held positions were cleared. */
  readonly onSaved: (plan: RoomPlan, outcome: { created: boolean; cleared: number }) => void;
  readonly onGone: () => void;
  /** "Delete plan" at the start of the foot: the dialog closes and the confirmation opens. Left out: no such button. */
  readonly onDeletePlan?: () => void;
  /** Takes the size instead of putRoomPlan, so no position is cleared and nothing is confirmed (the house, `setRoomPlaces`). */
  readonly send?: (size: { readonly width: number; readonly height: number }) => void;
  /** Called in place of saving: the room has a plan by now that was not read yet. */
  readonly onUnread?: (() => void) | undefined;
  /** Runs putRoomPlan when it is this write's turn (the house, behind what it still sends). */
  readonly turn?: (write: () => Promise<ApiResult<RoomPlan>>) => Promise<ApiResult<RoomPlan>>;
  /** Re-read the room and the plan (after a refusal, before Retry). */
  readonly onReload: () => Promise<RefreshResult<unknown>>;
}

/**
 * "Create plan for Patio" / "Change size of the plan" (CD4 RP-7 to RP-10) and the shrink
 * confirmation (RP-9). Width and Depth in metres; the request is whole centimetres. The drafts live
 * here, so a live re-read never overwrites what the user types; "unchanged" compares with the size
 * the dialog opened with.
 */
export function RoomPlanSizeDialog({
  room,
  plan,
  isOpen,
  isGone,
  onClose,
  onSaved,
  onGone,
  onDeletePlan,
  onReload,
  send,
  turn,
  onUnread,
}: RoomPlanSizeDialogProps) {
  const { api, refreshMe } = useSession();
  const intl = useIntl();
  const [width, setWidth] = useState('');
  const [depth, setDepth] = useState('');
  const [fieldErrors, setFieldErrors] = useState<SizeErrors>({});
  const [formError, setFormError] = useState<NormalizedApiError | null>(null);
  const [isSaving, setIsSaving] = useState(false);
  const [creating, setCreating] = useState(plan === null);
  const [shrink, setShrink] = useState<{ names: string[]; width: number; height: number } | null>(null);
  const widthRef = useRef<HTMLInputElement>(null);
  const depthRef = useRef<HTMLInputElement>(null);
  const wasOpen = useRef(false);
  const latest = useRef({ room, plan });
  // The plan the dialog opened with (null: create); "nothing changed" compares with it (RP-8).
  const opened = useRef<{ width: number; height: number } | null>(null);
  const [openedSize, setOpenedSize] = useState<{ width: number; height: number } | null>(null);
  useEffect(() => {
    latest.current = { room, plan };
  });

  const requestFocus = useFocusRequest();

  // Prefill when the dialog opens, from the plan as shown at that moment; never afterwards.
  useEffect(() => {
    if (isOpen && !wasOpen.current) {
      const current = latest.current.plan;
      opened.current = current ? { width: current.width, height: current.height } : null;
      setOpenedSize(opened.current);
      setCreating(current === null);
      setWidth(current ? formatMetres(intl, current.width) : '');
      setDepth(current ? formatMetres(intl, current.height) : '');
      setFieldErrors({});
      setFormError(null);
      setShrink(null);
    }
    wasOpen.current = isOpen;
  }, [isOpen, intl]);

  const blockedAlert = blockedAlertFor(intl, { isGone, canManage: room.rights.manage });

  /** The members whose held positions fall outside the new size (x > width or y > depth; RP-9). */
  function outside(newWidth: number, newHeight: number): string[] {
    const { room: held, plan: heldPlan } = latest.current;
    if (!heldPlan) {
      return [];
    }
    return held.members
      .filter((member) =>
        heldPlan.positions.some(
          (p) => p.speakerId === member.id && (p.x > newWidth || p.y > newHeight),
        ),
      )
      .map((member) => member.name);
  }

  function check() {
    const parsedWidth = parseSizeMetres(width);
    const parsedHeight = parseSizeMetres(depth);
    const errors: SizeErrors = {};
    if (!parsedWidth.ok) {
      errors.width = sizeProblemText(intl, 'width', parsedWidth.problem);
    }
    if (!parsedHeight.ok) {
      errors.height = sizeProblemText(intl, 'height', parsedHeight.problem);
    }
    setFormError(null);
    setFieldErrors(errors);
    if (!parsedWidth.ok || !parsedHeight.ok) {
      requestFocus(() => (errors.width ? widthRef.current : depthRef.current));
      return;
    }
    // Extra decimals are rounded silently; the fields show the rounded value (RP-8).
    setWidth(formatMetres(intl, parsedWidth.cm));
    setDepth(formatMetres(intl, parsedHeight.cm));
    const before = opened.current;
    if (before && before.width === parsedWidth.cm && before.height === parsedHeight.cm) {
      onClose();
      return;
    }
    if (onUnread) {
      onUnread();
      return;
    }
    if (send) {
      send({ width: parsedWidth.cm, height: parsedHeight.cm });
      return;
    }
    const names = outside(parsedWidth.cm, parsedHeight.cm);
    if (names.length > 0) {
      setShrink({ names, width: parsedWidth.cm, height: parsedHeight.cm });
      return;
    }
    void save(parsedWidth.cm, parsedHeight.cm);
  }

  async function save(newWidth: number, newHeight: number) {
    if (!api || isSaving) {
      return;
    }
    const heldIds = new Set(
      (latest.current.plan?.positions ?? [])
        .filter((p) => latest.current.room.members.some((m) => m.id === p.speakerId))
        .map((p) => p.speakerId),
    );
    setIsSaving(true);
    const write = () =>
      callApi(() =>
        api.client.PUT('/rooms/{roomId}/plan', {
          params: { path: { roomId: room.id } },
          body: { width: newWidth, height: newHeight },
        }),
      );
    const result = await (turn ? turn(write) : write());
    if (result.ok) {
      setIsSaving(false);
      setShrink(null);
      const kept = new Set(result.data.positions.map((p) => p.speakerId));
      const cleared = [...heldIds].filter((id) => !kept.has(id)).length;
      onSaved(result.data, { created: opened.current === null, cleared });
      return;
    }
    const { error } = result;
    // A refusal from the shrink confirmation goes back to the size dialog with the values kept.
    setShrink(null);
    if (error.code === 'validation_failed' && error.details.fields?.length) {
      const next: SizeErrors = {};
      for (const entry of error.details.fields) {
        if (entry.field === '/width') {
          next.width = rangeText(intl);
        } else if (entry.field === '/height') {
          next.height = rangeText(intl);
        }
      }
      if (next.width || next.height) {
        setIsSaving(false);
        setFieldErrors(next);
        requestFocus(() => (next.width ? widthRef.current : depthRef.current));
        return;
      }
    }
    // Any other failure: the plan on screen is unchanged; re-read it before a Retry (C8, E3, E4, E9).
    const again = await onReload();
    setIsSaving(false);
    // E4: a write's 404 is "Page not found" only when the room re-read says so too; otherwise the
    // dialog closes and the page shows the room's real state (C4.16 review D-2).
    if (!again.ok && again.error.code === 'not_found') {
      onGone();
      return;
    }
    if (error.code === 'not_found') {
      onClose();
      return;
    }
    if (error.code === 'forbidden') {
      void refreshMe();
    }
    setFormError(error);
  }

  const roomName = room.name;
  const shrinkCount = shrink?.names.length ?? 0;
  const shrinkText = intl.formatMessage(
    { id: 'rooms.plan.size.shrinkText' },
    { count: shrinkCount, names: nameList(intl, shrink?.names ?? []), roomName },
  );

  return (
    <>
      <ConfirmDialog
        isOpen={isOpen && shrink === null}
        title={
          creating
            ? intl.formatMessage({ id: 'rooms.plan.size.createTitle' }, { name: roomName })
            : intl.formatMessage({ id: 'rooms.plan.size.changeTitle' })
        }
        description={intl.formatMessage({ id: 'rooms.plan.size.help' }, rangeValues(intl))}
        confirmLabel={intl.formatMessage({ id: isSaving ? 'rooms.edit.saving' : 'common.action.save' })}
        cancelLabel={intl.formatMessage({ id: blockedAlert ? 'common.action.close' : 'common.action.cancel' })}
        confirmVariant="primary"
        isConfirming={isSaving}
        blockedAlert={blockedAlert}
        error={formError ? dialogError(intl, formError) : null}
        initialFocusRef={widthRef}
        leading={
          !creating && !blockedAlert && onDeletePlan ? (
            <Button type="button" variant="destructiveQuiet" isDisabled={isSaving} onPress={onDeletePlan}>
              {intl.formatMessage({ id: 'rooms.plan.deleteAction' })}
            </Button>
          ) : null
        }
        onConfirm={check}
        onCancel={onClose}
      >
        <div className={fieldStyles.fields}>
          <TextField
            ref={widthRef}
            label={intl.formatMessage({ id: 'rooms.plan.size.width' })}
            value={width}
            onChange={setWidth}
            isDisabled={isSaving}
            error={fieldErrors.width}
            inputMode="decimal"
            autoComplete="off"
            inputAddon={
              <span className={fieldStyles.unit} aria-hidden="true">
                {intl.formatMessage({ id: 'rooms.plan.unitMetres' })}
              </span>
            }
          />
          <TextField
            ref={depthRef}
            label={intl.formatMessage({ id: 'rooms.plan.size.depth' })}
            value={depth}
            onChange={setDepth}
            isDisabled={isSaving}
            error={fieldErrors.height}
            inputMode="decimal"
            autoComplete="off"
            inputAddon={
              <span className={fieldStyles.unit} aria-hidden="true">
                {intl.formatMessage({ id: 'rooms.plan.unitMetres' })}
              </span>
            }
          />
          {/* RP-20: someone else resized the plan while the dialog is open; the values are kept. */}
          {!creating &&
          openedSize &&
          plan &&
          (plan.width !== openedSize.width || plan.height !== openedSize.height) ? (
            <p role="status" className={styles.sizeNow}>
              {intl.formatMessage(
                { id: 'rooms.plan.size.nowIs' },
                { size: sizeText(intl, plan.width, plan.height) },
              )}
            </p>
          ) : null}
        </div>
      </ConfirmDialog>
      <ConfirmDialog
        isOpen={isOpen && shrink !== null}
        title={intl.formatMessage({ id: 'rooms.plan.size.shrinkTitle' })}
        description={shrinkText}
        confirmLabel={intl.formatMessage({ id: isSaving ? 'rooms.edit.saving' : 'rooms.plan.changeSize' })}
        isConfirming={isSaving}
        blockedAlert={blockedAlert}
        cancelLabel={intl.formatMessage({ id: blockedAlert ? 'common.action.close' : 'common.action.cancel' })}
        onConfirm={() => {
          if (shrink) {
            void save(shrink.width, shrink.height);
          }
        }}
        onCancel={() => setShrink(null)}
      />
    </>
  );
}
