import { useEffect, useRef, useState } from 'react';
import { useIntl, type IntlShape } from 'react-intl';
import { ConfirmDialog, TextField } from '../../components';
import { useFocusRequest } from '../../hooks/useFocusRequest';
import type { PlanPoint, PlanSize } from './planGeometry';
import { formatMetres, parsePositionMetres, sizeSentence, type MetresParse } from './planUnits';
import fieldStyles from '../shared/DialogFields.module.css';

/** What a save from the dialog came to: closed on success, else the reason stays in the dialog. */
export type PositionSaveOutcome =
  | { readonly ok: true }
  | {
      readonly ok: false;
      readonly message: string;
      readonly details?: string;
      /** The caller may not place this speaker any more (E6): only Close is left. */
      readonly blocked?: boolean;
    };

export interface RoomPlanPositionDialogProps {
  readonly isOpen: boolean;
  readonly speakerName: string;
  /** The plan as the screen holds it; the client check uses its size (RP-16). */
  readonly plan: PlanSize;
  /** The preview or the saved position, used to prefill when the dialog opens. */
  readonly initial: PlanPoint | null;
  readonly onSave: (point: PlanPoint) => Promise<PositionSaveOutcome>;
  readonly onClose: () => void;
  /** Other words where no plan is seen (the house): the line under the title and the label of the second field. */
  readonly words?: { readonly description: string; readonly bottom: string };
}

interface PositionErrors {
  x?: string;
  y?: string;
}

function positionProblemText(
  intl: IntlShape,
  problem: Exclude<MetresParse, { ok: true }>['problem'],
  maxCm: number,
): string {
  if (problem === 'out_of_range') {
    return intl.formatMessage({ id: 'rooms.plan.position.outOfRange' }, { max: formatMetres(intl, maxCm) });
  }
  return intl.formatMessage({ id: 'rooms.plan.notANumber' }, { example: formatMetres(intl, 450) });
}

/**
 * "Position of Deck" (CD4 RP-16, wireframe State 6): the precise alternative that needs neither a
 * pointer nor arrow keys. From the left and From the bottom in metres, checked against the plan size
 * held on screen, sent as whole centimetres; failures stay in the dialog.
 */
export function RoomPlanPositionDialog({
  isOpen,
  speakerName,
  plan,
  initial,
  onSave,
  onClose,
  words,
}: RoomPlanPositionDialogProps) {
  const intl = useIntl();
  const [left, setLeft] = useState('');
  const [bottom, setBottom] = useState('');
  const [fieldErrors, setFieldErrors] = useState<PositionErrors>({});
  const [failure, setFailure] = useState<Exclude<PositionSaveOutcome, { ok: true }> | null>(null);
  const [isSaving, setIsSaving] = useState(false);
  const leftRef = useRef<HTMLInputElement>(null);
  const bottomRef = useRef<HTMLInputElement>(null);
  const wasOpen = useRef(false);
  const latestInitial = useRef(initial);
  useEffect(() => {
    latestInitial.current = initial;
  });

  // Prefill once when the dialog opens; a live re-read never overwrites what the user types.
  useEffect(() => {
    if (isOpen && !wasOpen.current) {
      const start = latestInitial.current;
      setLeft(start ? formatMetres(intl, start.x) : '');
      setBottom(start ? formatMetres(intl, start.y) : '');
      setFieldErrors({});
      setFailure(null);
      setIsSaving(false);
    }
    wasOpen.current = isOpen;
  }, [isOpen, intl]);

  const requestFocus = useFocusRequest();

  async function check() {
    if (isSaving) {
      return;
    }
    const parsedX = parsePositionMetres(left, plan.width);
    const parsedY = parsePositionMetres(bottom, plan.height);
    const errors: PositionErrors = {};
    if (!parsedX.ok) {
      errors.x = positionProblemText(intl, parsedX.problem, plan.width);
    }
    if (!parsedY.ok) {
      errors.y = positionProblemText(intl, parsedY.problem, plan.height);
    }
    setFailure(null);
    setFieldErrors(errors);
    if (!parsedX.ok || !parsedY.ok) {
      requestFocus(() => (errors.x ? leftRef.current : bottomRef.current));
      return;
    }
    // Extra decimals are rounded silently, as in the size dialog (RP-8).
    setLeft(formatMetres(intl, parsedX.cm));
    setBottom(formatMetres(intl, parsedY.cm));
    setIsSaving(true);
    const outcome = await onSave({ x: parsedX.cm, y: parsedY.cm });
    setIsSaving(false);
    if (!outcome.ok) {
      setFailure(outcome);
    }
  }

  const blocked = failure?.blocked ? { title: failure.message } : null;

  return (
    <ConfirmDialog
      isOpen={isOpen}
      title={intl.formatMessage({ id: 'rooms.plan.position.title' }, { name: speakerName })}
      description={words?.description ?? intl.formatMessage(
        { id: 'rooms.plan.planIs' },
        { size: sizeSentence(intl, plan.width, plan.height) },
      )}
      confirmLabel={intl.formatMessage({ id: isSaving ? 'rooms.edit.saving' : 'common.action.save' })}
      cancelLabel={intl.formatMessage({ id: blocked ? 'common.action.close' : 'common.action.cancel' })}
      confirmVariant="primary"
      isConfirming={isSaving}
      blockedAlert={blocked}
      error={failure && !failure.blocked ? { message: failure.message, details: failure.details } : null}
      initialFocusRef={leftRef}
      onConfirm={() => void check()}
      onCancel={onClose}
    >
      <div className={fieldStyles.fields}>
        <TextField
          ref={leftRef}
          label={intl.formatMessage({ id: 'rooms.plan.position.left' })}
          value={left}
          onChange={setLeft}
          isDisabled={isSaving}
          error={fieldErrors.x}
          inputMode="decimal"
          autoComplete="off"
          inputAddon={
            <span className={fieldStyles.unit} aria-hidden="true">
              {intl.formatMessage({ id: 'rooms.plan.unitMetres' })}
            </span>
          }
        />
        <TextField
          ref={bottomRef}
          label={words?.bottom ?? intl.formatMessage({ id: 'rooms.plan.position.bottom' })}
          value={bottom}
          onChange={setBottom}
          isDisabled={isSaving}
          error={fieldErrors.y}
          inputMode="decimal"
          autoComplete="off"
          inputAddon={
            <span className={fieldStyles.unit} aria-hidden="true">
              {intl.formatMessage({ id: 'rooms.plan.unitMetres' })}
            </span>
          }
        />
      </div>
    </ConfirmDialog>
  );
}
