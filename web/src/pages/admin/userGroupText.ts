import type { IntlShape } from 'react-intl';
import { codePointLength, type UserGroup } from '../../api';
import { NAME_MAX } from '../shared/limits';
import { joinNames } from '../shared/format';

/** "3 members", "1 member", "No members" (UL-2, from `memberCount`). */
function memberCountText(intl: IntlShape, count: number): string {
  return intl.formatMessage({ id: 'admin.userGroups.memberCount' }, { count });
}

/** "Anna, Bert, Lena and 4 more"; without names (still loading, or refused) the number alone. */
export function memberNamesText(intl: IntlShape, names: readonly string[], count: number): string {
  if (names.length === 0 || count === 0) return memberCountText(intl, count);
  const shown = names.slice(0, names.length > 4 ? 3 : 4);
  const more = Math.max(count, names.length) - shown.length;
  const list = shown.join(', ');
  return more > 0 ? intl.formatMessage({ id: 'admin.userGroups.memberMore' }, { names: list, count: more }) : list;
}

/** The client check of a name after trimming (E1, DR-PERM-003); null when valid. */
export function nameProblem(intl: IntlShape, name: string): string | null {
  const trimmed = name.trim();
  if (trimmed === '') {
    return intl.formatMessage({ id: 'admin.userGroups.dialog.nameEmpty' });
  }
  return codePointLength(trimmed) > NAME_MAX
    ? intl.formatMessage({ id: 'admin.userGroups.dialog.nameTooLong' }, { max: NAME_MAX })
    : null;
}

/** The server's field problem for `/name` in the same texts (E1). */
export function serverNameProblem(intl: IntlShape, problem: string): string {
  return problem === 'too_long'
    ? intl.formatMessage({ id: 'admin.userGroups.dialog.nameTooLong' }, { max: NAME_MAX })
    : intl.formatMessage({ id: 'admin.userGroups.dialog.nameEmpty' });
}

/** E2: names the clash. */
export function nameTakenText(intl: IntlShape, name: string): string {
  return intl.formatMessage({ id: 'admin.userGroups.dialog.nameTaken' }, { name });
}

/** "Bert", "Bert and Carla", "Bert, Carla and Dora", in the active language. */
/** The consequence text of UD-3, from the group the screen holds. */
export function userGroupDeletionDescription(intl: IntlShape, group: UserGroup): string {
  const { name, memberCount } = group;
  return memberCount === 0
    ? intl.formatMessage({ id: 'admin.userGroups.dialog.deleteNoMembers' }, { name })
    : intl.formatMessage({ id: 'admin.userGroups.dialog.deleteMembers' }, { name, count: memberCount });
}

/** UD-7: "Bert will be removed. He keeps his account and loses access he has only through Kids." */
export function removalText(
  intl: IntlShape,
  removed: readonly string[],
  groupName: string,
  remaining: number,
): string {
  if (removed.length === 0) {
    return '';
  }
  if (remaining === 0) {
    return intl.formatMessage({ id: 'admin.userGroups.members.removalNone' }, { group: groupName });
  }
  return removed.length === 1
    ? intl.formatMessage(
        { id: 'admin.userGroups.members.removalOne' },
        { name: removed[0], group: groupName },
      )
    : intl.formatMessage(
        { id: 'admin.userGroups.members.removalMany' },
        { names: joinNames(intl, removed), group: groupName },
      );
}

/** UD-7: what changed meanwhile, or null. */
export function changedMeanwhileText(
  intl: IntlShape,
  addedByOthers: readonly string[],
  removedByOthers: readonly string[],
): string | null {
  const parts: string[] = [];
  if (addedByOthers.length > 0) {
    parts.push(
      intl.formatMessage(
        { id: 'admin.userGroups.members.wasAdded' },
        { names: joinNames(intl, addedByOthers), count: addedByOthers.length },
      ),
    );
  }
  if (removedByOthers.length > 0) {
    parts.push(
      intl.formatMessage(
        { id: 'admin.userGroups.members.wasRemoved' },
        { names: joinNames(intl, removedByOthers), count: removedByOthers.length },
      ),
    );
  }
  if (parts.length === 0) {
    return null;
  }
  return intl.formatMessage(
    { id: 'admin.userGroups.members.changedMeanwhile' },
    { parts: intl.formatList(parts, { type: 'conjunction' }) },
  );
}

/** "Unsaved changes: 2 added, 1 removed." */
export function unsavedStatus(intl: IntlShape, added: number, removed: number): string {
  const parts: string[] = [];
  if (added > 0) {
    parts.push(intl.formatMessage({ id: 'admin.userGroups.members.partAdded' }, { count: added }));
  }
  if (removed > 0) {
    parts.push(intl.formatMessage({ id: 'admin.userGroups.members.partRemoved' }, { count: removed }));
  }
  return intl.formatMessage(
    { id: 'admin.userGroups.members.unsaved' },
    { parts: intl.formatList(parts, { type: 'unit', style: 'long' }) },
  );
}
