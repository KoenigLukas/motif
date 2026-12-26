import { useIntl, type IntlShape } from 'react-intl';
import type { UserRights } from '../../api';
import { Badge, EntityIcon, type ProvenanceSource } from '../../components';
import { useOriginEntity } from '../../theme';

export type EffectiveRight = UserRights['effective']['speakers'][number];

/**
 * One `via` entry as a provenance chip (CD4 ER-2, E11). The same names as `viaTextFor`: rooms and
 * speaker groups from the effective rights shown, user groups from `userGroupNames` (administrators
 * only); a user group source links to its screen. A name that cannot be resolved gives the generic
 * text, never an ID (NFR-APP-001).
 */
export function viaSource(
  via: EffectiveRight['via'][number],
  rights: UserRights,
  userGroupNames?: ReadonlyMap<string, string>,
): ProvenanceSource {
  const nameOf = (list: readonly EffectiveRight[]) =>
    list.find((item) => item.itemId === via.id)?.name;
  switch (via.source) {
    case 'administrator':
    case 'direct':
      return { kind: via.source };
    case 'userGroup': {
      const name = via.id ? userGroupNames?.get(via.id) : undefined;
      return name && via.id
        ? { kind: 'userGroup', name, href: `/admin/user-groups/${via.id}` }
        : { kind: 'userGroup' };
    }
    case 'room':
      return { kind: 'room', name: nameOf(rights.effective.rooms) };
    case 'speakerGroup':
      return { kind: 'speakerGroup', name: nameOf(rights.effective.speakerGroups) };
  }
}

/**
 * "(can play)", "(can manage)" or "(can play and manage)" for one `via` entry, none when it gives
 * neither: which right the source gives, in words (D-206, flow ER-2), on the administrator's
 * effective-rights view and on the profile page's rights card alike.
 */
export function viaRightsText(
  intl: IntlShape,
  via: EffectiveRight['via'][number],
): string | undefined {
  const given = via.use && via.manage ? 'both' : via.manage ? 'manage' : via.use ? 'use' : null;
  return given ? intl.formatMessage({ id: 'components.rights.viaGives' }, { given }) : undefined;
}

/**
 * Text of one `via` entry (flows/profile-and-admin-accounts.md PA-4, E16, Q1). Room and
 * speaker group names come from the effective rights shown; a user group has a name only
 * where the caller may read it (an administrator, FR-PERM-008), and no raw ID is ever shown
 * (NFR-APP-001).
 */
export function viaTextFor(
  intl: IntlShape,
  via: EffectiveRight['via'][number],
  rights: UserRights,
  userGroupNames?: ReadonlyMap<string, string>,
): string {
  const nameOf = (list: readonly EffectiveRight[]) =>
    list.find((item) => item.itemId === via.id)?.name;
  switch (via.source) {
    case 'administrator':
      return intl.formatMessage({ id: 'components.rights.administrator' });
    case 'direct':
      return intl.formatMessage({ id: 'components.rights.direct' });
    case 'userGroup': {
      const name = via.id ? userGroupNames?.get(via.id) : undefined;
      return name
        ? intl.formatMessage({ id: 'components.rights.throughUserGroup' }, { name })
        : intl.formatMessage({ id: 'components.rights.throughAUserGroup' });
    }
    case 'room': {
      const name = nameOf(rights.effective.rooms);
      return name
        ? intl.formatMessage({ id: 'components.rights.throughRoom' }, { name })
        : intl.formatMessage({ id: 'components.rights.throughARoom' });
    }
    case 'speakerGroup': {
      const name = nameOf(rights.effective.speakerGroups);
      return name
        ? intl.formatMessage({ id: 'components.rights.throughSpeakerGroup' }, { name })
        : intl.formatMessage({ id: 'components.rights.throughASpeakerGroup' });
    }
  }
}

/** "Can play" and "Can manage" badges of one effective right; neutral and accent styling as in the wireframes. */
export function RightsBadges({ item }: { readonly item: EffectiveRight }) {
  const intl = useIntl();
  return (
    <>
      {item.use ? (
        <Badge variant="can-play" label={intl.formatMessage({ id: 'components.rights.canPlay' })} />
      ) : null}
      {item.manage ? (
        <Badge variant="can-manage" label={intl.formatMessage({ id: 'components.rights.canManage' })} />
      ) : null}
    </>
  );
}

/**
 * The icon of one effective-rights row of a room or speaker group (ADR 0118): its own symbol, the
 * chosen one from the loaded room and group lists, else the one its name suggests, else the house or
 * the layers. No request of its own; the category heading keeps the kind's icon.
 */
export function RightsEntityIcon({
  kind,
  item,
}: {
  readonly kind: 'room' | 'speakerGroup';
  readonly item: EffectiveRight;
}) {
  const entity = useOriginEntity({ kind, id: item.itemId }, item.name);
  return <EntityIcon kind={kind} entity={entity} size="sm" />;
}
