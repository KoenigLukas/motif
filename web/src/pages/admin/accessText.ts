import type { IntlShape } from 'react-intl';
import type { Grant, GrantsByKind } from '../../api';
import type { AccessValue } from '../../components';
import type { MessageId } from '../../i18n';
import { joinNames } from '../shared/format';

/** The `itemKind` path values of replaceUserGrants and replaceUserGroupGrants. */
export type AccessKind = 'speakers' | 'rooms' | 'speaker-groups' | 'libraries';

export const ACCESS_KINDS: readonly AccessKind[] = ['speakers', 'rooms', 'speaker-groups', 'libraries'];

/** Whose grants the editor sets: a user's direct grants or a user group's grants (GE-1). */
export type AccessOwner =
  | { readonly type: 'user'; readonly id: string; readonly name: string }
  | { readonly type: 'userGroup'; readonly id: string; readonly name: string };

interface KindInfo {
  /** The `GrantsByKind` key (also the token in the message ids and ICU selects). */
  readonly key: keyof GrantsByKind;
}

export const KIND_TEXT: Record<AccessKind, KindInfo> = {
  speakers: { key: 'speakers' },
  rooms: { key: 'rooms' },
  'speaker-groups': { key: 'speakerGroups' },
  libraries: { key: 'libraries' },
};

type KindPart = 'title' | 'plural' | 'itemHeader' | 'save';

/** One word or label of a kind: "Speakers", "speakers", "Speaker", "Save speaker access". */
export function kindText(intl: IntlShape, kind: AccessKind, part: KindPart): string {
  return intl.formatMessage({ id: `admin.access.kind.${KIND_TEXT[kind].key}.${part}` as MessageId });
}

export const NO_ACCESS: AccessValue = { play: false, manage: false };

export function sameAccess(a: AccessValue, b: AccessValue): boolean {
  return a.play === b.play && a.manage === b.manage;
}

/** A stored grant set as a map from item ID to its rights. */
export function grantMap(grants: readonly Grant[]): Map<string, AccessValue> {
  return new Map(grants.map((grant) => [grant.itemId, { play: true, manage: grant.manage }]));
}

/** GE-5: the hint under a section heading. */
export function hintText(intl: IntlShape, kind: AccessKind, owner: AccessOwner): string {
  if (kind === 'speakers') {
    return intl.formatMessage({ id: 'admin.access.hintSpeakers' });
  }
  if (kind === 'libraries') {
    return intl.formatMessage({ id: 'admin.access.hintLibraries' });
  }
  return intl.formatMessage(
    { id: owner.type === 'user' ? 'admin.access.hintUser' : 'admin.access.hintGroup' },
    { kind: KIND_TEXT[kind].key, name: owner.name },
  );
}

/** "1 speaker", "3 speakers", "No speakers": the secondary line of a room or speaker group row. */
export function speakerCountText(intl: IntlShape, count: number): string {
  return intl.formatMessage({ id: 'admin.access.speakerCount' }, { count });
}

/** GE-6: "Unsaved changes: 1 added, 1 changed, 1 removed." */
export function accessUnsavedStatus(
  intl: IntlShape,
  added: number,
  changed: number,
  removed: number,
): string {
  const parts: string[] = [];
  if (added > 0) {
    parts.push(intl.formatMessage({ id: 'admin.access.partAdded' }, { count: added }));
  }
  if (changed > 0) {
    parts.push(intl.formatMessage({ id: 'admin.access.partChanged' }, { count: changed }));
  }
  if (removed > 0) {
    parts.push(intl.formatMessage({ id: 'admin.access.partRemoved' }, { count: removed }));
  }
  return intl.formatMessage(
    { id: 'admin.access.unsaved' },
    { parts: intl.formatList(parts, { type: 'unit', style: 'long' }) },
  );
}

/** "1 item no longer exists." */
export function goneItemsText(intl: IntlShape, count: number): string {
  return intl.formatMessage({ id: 'admin.access.goneItems' }, { count });
}

/** GE-7 title: "Save access to speakers for Bert?" or "... for user group Kids?". */
export function saveTitle(intl: IntlShape, kind: AccessKind, owner: AccessOwner): string {
  return intl.formatMessage(
    { id: owner.type === 'user' ? 'admin.access.saveTitleUser' : 'admin.access.saveTitleGroup' },
    { kinds: kindText(intl, kind, 'plural'), name: owner.name },
  );
}

/** GE-7 toast: "Access to speakers saved for Bert." or "... for user group Kids.". */
export function savedToast(intl: IntlShape, kind: AccessKind, owner: AccessOwner): string {
  return intl.formatMessage(
    { id: owner.type === 'user' ? 'admin.access.savedToastUser' : 'admin.access.savedToastGroup' },
    { kinds: kindText(intl, kind, 'plural'), name: owner.name },
  );
}

/** The toast of a save that failed out of sight: "Access to speakers for Bert could not be saved." */
export function notSavedToast(intl: IntlShape, kind: AccessKind, owner: AccessOwner): string {
  return intl.formatMessage(
    { id: owner.type === 'user' ? 'admin.access.notSavedToastUser' : 'admin.access.notSavedToastGroup' },
    { kinds: kindText(intl, kind, 'plural'), name: owner.name },
  );
}

/** One revoked or lowered grant of a save: "Deck (play and manage)", "Grill (manage)". */
export interface LostAccess {
  readonly name: string;
  readonly lost: 'play' | 'manage' | 'both';
}

function lostText(intl: IntlShape, entry: LostAccess): string {
  return intl.formatMessage({ id: 'admin.access.lost' }, { name: entry.name, lost: entry.lost });
}

/** GE-7 body paragraphs of the confirmation, in order. */
export function confirmationParagraphs(
  intl: IntlShape,
  kind: AccessKind,
  owner: AccessOwner,
  lost: readonly LostAccess[],
  resultIsEmpty: boolean,
  changedText: string | null,
): string[] {
  const paragraphs: string[] = [];
  const kinds = kindText(intl, kind, 'plural');
  const items = intl.formatList(
    lost.map((entry) => lostText(intl, entry)),
    { type: 'unit', style: 'long' },
  );
  if (owner.type === 'user') {
    if (resultIsEmpty) {
      paragraphs.push(intl.formatMessage({ id: 'admin.access.userNoAccess' }, { name: owner.name, kinds }));
    } else if (lost.length > 0) {
      paragraphs.push(intl.formatMessage({ id: 'admin.access.userLose' }, { name: owner.name, items }));
    }
    if (resultIsEmpty || lost.length > 0) {
      // A library grant never gives access to a speaker, room or group: the library section says so.
      paragraphs.push(
        intl.formatMessage(
          { id: kind === 'libraries' ? 'admin.access.userKeepsLibraries' : 'admin.access.userKeeps' },
          { name: owner.name },
        ),
      );
    }
  } else if (resultIsEmpty) {
    paragraphs.push(intl.formatMessage({ id: 'admin.access.groupNoAccess' }, { name: owner.name, kinds }));
  } else if (lost.length > 0) {
    paragraphs.push(intl.formatMessage({ id: 'admin.access.groupLose' }, { name: owner.name, items }));
    paragraphs.push(intl.formatMessage({ id: 'admin.access.groupKeeps' }));
  }
  if (changedText) {
    paragraphs.push(changedText);
  }
  return paragraphs;
}

/** GE-7: what another administrator changed meanwhile, or null when the stored set did not move. */
export function accessChangedMeanwhileText(
  intl: IntlShape,
  added: readonly string[],
  changed: readonly string[],
  removed: readonly string[],
): string | null {
  const parts: string[] = [];
  const part = (id: MessageId, names: readonly string[]) => {
    if (names.length > 0) {
      parts.push(intl.formatMessage({ id }, { names: joinNames(intl, names), count: names.length }));
    }
  };
  part('admin.access.wasAdded', added);
  part('admin.access.wasChanged', changed);
  part('admin.access.wasRemoved', removed);
  if (parts.length === 0) {
    return null;
  }
  return intl.formatMessage(
    { id: 'admin.access.changedMeanwhile' },
    { parts: intl.formatList(parts, { type: 'conjunction' }) },
  );
}

/** GE-9: the text that replaces the editor for an administrator account. */
export function administratorAccessLines(intl: IntlShape, name: string, storedItems: number): string[] {
  const lines = [intl.formatMessage({ id: 'admin.access.administratorLine' }, { name })];
  if (storedItems > 0) {
    lines.push(intl.formatMessage({ id: 'admin.access.administratorStored' }, { name, count: storedItems }));
  }
  return lines;
}

/** GE-9: polite status when the account became an administrator while the editor held edits. */
export function discardedForAdministratorMessage(intl: IntlShape, name: string): string {
  return intl.formatMessage({ id: 'admin.access.discardedForAdministrator' }, { name });
}
