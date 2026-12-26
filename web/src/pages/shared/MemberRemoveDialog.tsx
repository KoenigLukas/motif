import { useState } from 'react';
import { useIntl, type IntlShape } from 'react-intl';
import type { ApiResult, SpeakerRef } from '../../api';
import { ConfirmDialog } from '../../components';
import type { NormalizedApiError } from '../../errors';
import {
  memberFailureText,
  type MembersChange,
  type MembersVariant,
} from './membersText';

/** MB-6 consequence text: access given through the item ends, direct access stays (FR-PERM-007). */
export function removeDescription(
  intl: IntlShape,
  variant: MembersVariant,
  speakerName: string,
  itemName: string,
): string {
  return intl.formatMessage(
    {
      id:
        variant === 'room'
          ? 'components.members.removeDescriptionRoom'
          : 'components.members.removeDescriptionGroup',
    },
    { speaker: speakerName, item: itemName },
  );
}

export interface MemberRemoveDialogProps<T> {
  readonly variant: MembersVariant;
  readonly itemName: string;
  readonly speaker: SpeakerRef;
  readonly save: (change: MembersChange) => Promise<ApiResult<T>>;
  readonly onRemoved: (item: T) => void;
  readonly onClose: () => void;
  readonly onGone: () => void;
  /** Re-reads the item (and the rights after a refusal); `gone` when the item no longer reads. */
  readonly onRefused: (error: NormalizedApiError) => Promise<{ gone: boolean }>;
}

/** "Remove Deck from Patio?" (CD4 MB-6, FR-APP-007). Cancel has the initial focus and sends nothing. */
export function MemberRemoveDialog<T>({
  variant,
  itemName,
  speaker,
  save,
  onRemoved,
  onClose,
  onGone,
  onRefused,
}: MemberRemoveDialogProps<T>) {
  const intl = useIntl();
  const [isRemoving, setIsRemoving] = useState(false);
  const [error, setError] = useState<{ message: string; details?: string } | null>(null);
  const [gone, setGone] = useState(false);

  async function remove() {
    if (isRemoving) {
      return;
    }
    setIsRemoving(true);
    setError(null);
    const result = await save({ removeSpeakerIds: [speaker.id] });
    if (result.ok) {
      onRemoved(result.data);
      return;
    }
    const reread = await onRefused(result.error);
    setIsRemoving(false);
    if (result.error.code === 'not_found' && reread.gone) {
      setGone(true);
      return;
    }
    const text = memberFailureText(intl, result.error, itemName);
    setError({
      message: text.body ? `${text.title} ${text.body}` : text.title,
      details: text.details,
    });
  }

  return (
    <ConfirmDialog
      isOpen
      title={intl.formatMessage(
        { id: 'components.members.removeTitle' },
        { speaker: speaker.name, item: itemName },
      )}
      description={removeDescription(intl, variant, speaker.name, itemName)}
      confirmLabel={intl.formatMessage({
        id: isRemoving
          ? 'components.members.removing'
          : variant === 'room'
            ? 'components.members.removeFromRoom'
            : 'components.members.removeFromGroup',
      })}
      cancelLabel={intl.formatMessage({ id: gone ? 'common.action.close' : 'common.action.cancel' })}
      isConfirming={isRemoving}
      error={error}
      blockedAlert={gone ? { title: intl.formatMessage({ id: 'errors.notFound.message' }) } : null}
      onConfirm={() => void remove()}
      onCancel={() => (gone ? onGone() : onClose())}
    />
  );
}
