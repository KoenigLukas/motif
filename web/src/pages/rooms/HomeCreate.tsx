import { useRef, useState } from 'react';
import { useIntl } from 'react-intl';
import { useNavigate } from 'react-router';
import type { Speaker } from '../../api';
import { EntityIcon, RowMenu, useToast } from '../../components';
import { useFocusHelpers } from '../../hooks/useFocusHelpers';
import type { Resource } from '../../hooks/useResource';
import { ChevronDownIcon } from '../../icons';
import { useSession } from '../../session/SessionContext';
import { SpeakerGroupCreateDialog } from '../speaker-groups/SpeakerGroupCreateDialog';
import { RoomCreateDialog } from './RoomCreateDialog';
import styles from './Home.module.css';

/**
 * The one Create on Home. A room is for administrators; a speaker group also for whoever manages a speaker
 * (SG-2), which the speakers' own read answers, so the button may come a moment later.
 */
export function HomeCreate({ speakers }: { readonly speakers: Resource<readonly Speaker[]> }) {
  const intl = useIntl();
  const navigate = useNavigate();
  const { me } = useSession();
  const { addToast } = useToast();
  const { focusAfterDialog } = useFocusHelpers();
  const boxRef = useRef<HTMLDivElement>(null);
  const [open, setOpen] = useState<'room' | 'speakerGroup' | null>(null);
  const isAdmin = me?.isAdmin === true;
  const mayGroup = isAdmin || (speakers.state.status === 'ready' && speakers.state.data.some(({ rights }) => rights.manage));
  if (!mayGroup && open === null) return null;

  const close = () => {
    setOpen(null);
    focusAfterDialog(() => boxRef.current?.querySelector('button'));
  };
  const created = (title: string, address: string) => {
    setOpen(null);
    addToast({ variant: 'success', title });
    void navigate(address);
  };
  return (
    <div ref={boxRef} className={styles.create}>
      {mayGroup ? (
        <RowMenu
          label={intl.formatMessage({ id: 'home.create.label' })}
          icon={
            <>
              {intl.formatMessage({ id: 'home.create.label' })}
              <ChevronDownIcon size="sm" />
            </>
          }
          items={[
            ...(isAdmin ? [{ id: 'room', label: intl.formatMessage({ id: 'home.create.room' }), icon: <EntityIcon kind="room" aria-hidden="true" /> }] : []),
            { id: 'speakerGroup', label: intl.formatMessage({ id: 'home.create.speakerGroup' }), icon: <EntityIcon kind="speakerGroup" aria-hidden="true" /> },
          ]}
          onAction={(id) => setOpen(id === 'room' ? 'room' : 'speakerGroup')}
        />
      ) : null}
      {isAdmin || open === 'room' ? (
        <RoomCreateDialog
          isOpen={open === 'room'}
          onClose={close}
          onCreated={({ id, name }) => created(intl.formatMessage({ id: 'rooms.list.created' }, { name }), `/rooms/${id}`)}
        />
      ) : null}
      <SpeakerGroupCreateDialog
        isOpen={open === 'speakerGroup'}
        speakers={speakers}
        onClose={close}
        onCreated={({ id, name }) =>
          created(intl.formatMessage({ id: 'speakerGroups.list.created' }, { name }), `/speaker-groups/${id}`)
        }
      />
    </div>
  );
}
