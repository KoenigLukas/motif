import { useRef, useState, type ReactNode } from 'react';
import { useIntl } from 'react-intl';
import type { PlaybackSession } from '../../api';
import { ConfirmDialog, useErrorToast, useToast } from '../../components';
import { apiErrorTexts } from '../../errors';
import { useSession } from '../../session/SessionContext';
import { addPlace, busyWith, removePlace, unreleasedOf, unreleasedToast } from '../shared/placeTargets';
import { usePlaceState, type HomePlace } from '../shared/usePlaceState';

/** The playback of a place that can go on in another one; null: nothing plays there, or it is bound to its speakers. */
export function useMovable(place: HomePlace): PlaybackSession | null {
  const state = usePlaceState(place);
  const session = state.kind === 'own' ? state.session : state.kind === 'guest' ? state.worn : undefined;
  return session?.canControl && session.source.kind === 'file' && session.lifecycle === 'active' ? session : null;
}

interface PlannedMove {
  readonly session: PlaybackSession;
  readonly from: HomePlace;
  readonly to: HomePlace;
}

export interface MoveMusic {
  readonly move: (session: PlaybackSession, from: HomePlace, to: HomePlace) => void;
  /** The question whether the other music there may stop. */
  readonly question: ReactNode;
}

/** Takes music from one place to another: the new place joins the playback, then the old one leaves it, so the playback goes on where it was. */
export function useMoveMusic(): MoveMusic {
  const { api, refreshSessions } = useSession();
  const { addToast } = useToast();
  const failed = useErrorToast();
  const intl = useIntl();
  const [asked, setAsked] = useState<(PlannedMove & { readonly sessionIds: readonly string[] }) | null>(null);
  const isRunning = useRef(false);

  const run = async (move: PlannedMove, taken: readonly string[] | null) => {
    if (!api || isRunning.current) return;
    isRunning.current = true;
    const { session, from, to } = move;
    const joined = await addPlace(api, session.id, to, taken);
    const left = joined.ok ? await removePlace(api, session.id, from) : null;
    isRunning.current = false;
    void refreshSessions();
    if (!joined.ok) {
      const sessionIds = busyWith(joined.error) ?? [];
      if (sessionIds.length > 0) setAsked({ ...move, sessionIds });
      else failed(joined.error);
      return;
    }
    if (!left?.ok) {
      // The new place has joined: the music plays in both, which is neither moved nor refused.
      if (left) addToast({ variant: 'warning', title: intl.formatMessage({ id: 'house.move.stillThere' }, { name: to.name, from: from.name }), body: apiErrorTexts(intl, left.error).message });
      return;
    }
    const back = async () => {
      const again = await addPlace(api, session.id, from, null);
      if (!again.ok) failed(again.error);
      void refreshSessions();
    };
    addToast({
      variant: 'success',
      title: intl.formatMessage({ id: 'house.move.done' }, { name: to.name }),
      action: { label: intl.formatMessage({ id: 'house.move.both' }, { name: from.name }), onPress: () => void back() },
    });
    const unreleased = unreleasedOf(left.data.members);
    if (unreleased.length > 0) addToast(unreleasedToast(intl, session, unreleased));
  };

  return {
    move: (session, from, to) => void run({ session, from, to }, null),
    question: asked ? (
      <ConfirmDialog
        isOpen
        title={intl.formatMessage({ id: 'house.move.askTitle' }, { name: asked.to.name })}
        description={intl.formatMessage({ id: 'house.move.ask' }, { name: asked.to.name })}
        confirmLabel={intl.formatMessage({ id: 'house.move.confirm' })}
        confirmVariant="primary"
        onConfirm={() => {
          setAsked(null);
          void run(asked, asked.sessionIds);
        }}
        onCancel={() => setAsked(null)}
      />
    ) : null,
  };
}
