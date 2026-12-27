import { useState, type ReactNode } from 'react';
import { useIntl } from 'react-intl';
import {
  EmptyState,
  EntityIcon,
  SectionPane,
  Segments,
  SettingRow,
  SettingRows,
  SkeletonList,
} from '../../components';
import { ErrorNotice } from './ErrorNotice';
import styles from './Profile.module.css';
import { RightsEntityIcon, viaRightsText, viaTextFor, type EffectiveRight } from '../shared/rights';
import type { Load } from '../../hooks/useResource';
import type { UserRights } from '../../api';

type Kind = 'speakers' | 'rooms' | 'speakerGroups';

const KIND_TEXT = {
  speakers: 'profile.rights.speakers',
  rooms: 'profile.rights.rooms',
  speakerGroups: 'profile.rights.speakerGroups',
} as const;

export interface RightsCardProps {
  readonly state: Load<UserRights>;
  readonly isAdmin: boolean;
  readonly onRetry: () => void;
}

/**
 * "You may use" on /profile (PA-4; FR-APP-011, FR-PERM-010, NFR-APP-001): segments for the kind, one
 * row each with what the user may do. A row names its sources, but not a direct grant that is the only one;
 * with several, each says which right it gives (E16, D-206).
 */
export function RightsCard({ state, isAdmin, onRetry }: RightsCardProps) {
  const intl = useIntl();
  const [chosen, setChosen] = useState<Kind | null>(null);
  let content: ReactNode;
  if (state.status === 'loading') {
    content = <SkeletonList statusText={intl.formatMessage({ id: 'profile.rights.loading' })} rows={2} />;
  } else if (state.status === 'error') {
    content = <ErrorNotice error={state.error} onRetry={onRetry} fills />;
  } else if (isAdmin) {
    content = <p className={styles.soft}>{intl.formatMessage({ id: 'profile.rights.adminBody' })}</p>;
  } else {
    const rights = state.data;
    const lists: Readonly<Record<Kind, readonly EffectiveRight[]>> = rights.effective;
    const kinds = (Object.keys(KIND_TEXT) as Kind[]).filter((kind) => lists[kind].length > 0);
    const kind = chosen && kinds.includes(chosen) ? chosen : kinds[0];
    if (!kind) {
      content = (
        <EmptyState
          title={intl.formatMessage({ id: 'profile.rights.none' })}
          body={intl.formatMessage({ id: 'profile.rights.noneBody' })}
        />
      );
    } else {
      const kindName = intl.formatMessage({ id: KIND_TEXT[kind] });
      content = (
        <>
          {kinds.length > 1 ? (
            <Segments<Kind>
              wraps
              label={intl.formatMessage({ id: 'profile.rights.kind' })}
              value={kind}
              options={kinds.map((value) => ({ value, label: intl.formatMessage({ id: KIND_TEXT[value] }) }))}
              onChange={setChosen}
              className={styles.kinds}
            />
          ) : null}
          <SettingRows label={kindName}>
            {lists[kind].map((item) => (
              <SettingRow
                key={item.itemId}
                lead={
                  kind === 'speakers' ? (
                    <EntityIcon kind="speaker" size="md" />
                  ) : (
                    <RightsEntityIcon kind={kind === 'rooms' ? 'room' : 'speakerGroup'} item={item} />
                  )
                }
                leadTile={kind !== 'speakers'}
                title={item.name}
                note={
                  <>
                    {[item.use ? intl.formatMessage({ id: 'components.rights.canPlay' }) : null, item.manage ? intl.formatMessage({ id: 'components.rights.canManage' }) : null]
                      .filter(Boolean)
                      .join(' · ')}
                    {item.via.length > 1 || (item.via[0] && item.via[0].source !== 'direct') ? (
                      <span className={styles.sources}>
                        {item.via
                          .map((via) => `${viaTextFor(intl, via, rights)} ${item.via.length > 1 ? (viaRightsText(intl, via) ?? '') : ''}`.trim())
                          .join(' · ')}
                      </span>
                    ) : null}
                  </>
                }
              />
            ))}
          </SettingRows>
        </>
      );
    }
  }
  return (
    <SectionPane title={intl.formatMessage({ id: 'profile.rights.title' })}>{content}</SectionPane>
  );
}
