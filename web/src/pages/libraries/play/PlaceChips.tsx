import { useRef } from 'react';
import { Label, Radio, RadioGroup } from 'react-aria-components';
import { useIntl } from 'react-intl';
import { EntityIcon, FigureBars } from '../../../components';
import { useChosenInView } from '../../../hooks/useChosenInView';
import vhStyles from '../../../components/visuallyHidden.module.css';
import { hueProps, litProps, usePlaceFigure, usePlaceHue } from '../../../theme';
import { usePlacePlayback } from '../../shared/usePlacePlayback';
import { isSamePlace, playsIn, type Place } from './readPlaces';
import type { Places } from './usePlaces';
import styles from './PlaceChips.module.css';

export interface PlaceChipsProps {
  readonly places: Pick<Places, 'places' | 'chosen' | 'choose'>;
  /** Why nothing can start in the chosen place now (`LibraryPlay.reason`). */
  readonly reason?: string | null;
  /** The ID the disabled Play buttons point to (`LibraryPlay.reasonId`). */
  readonly reasonId?: string;
}

const keyOf = ({ kind, id }: Pick<Place, 'kind' | 'id'>) => `${kind}:${id}`;

/** Where the music starts: one chip for each place, in one row that scrolls on a phone. */
export function PlaceChips({ places: { places, chosen, choose }, reason = null, reasonId }: PlaceChipsProps) {
  const intl = useIntl();
  const row = useRef<HTMLDivElement>(null);
  useChosenInView(row, '[data-selected]', `${chosen === null ? '' : keyOf(chosen)} ${places.length}`);
  if (places.length === 0 || chosen === null) return null;
  return (
    <div className={styles.block}>
      <RadioGroup
        orientation="horizontal"
        className={styles.group}
        value={keyOf(chosen)}
        onChange={(key) => {
          const place = places.find((candidate) => keyOf(candidate) === key);
          if (place) choose(place);
        }}
      >
        <Label className={styles.label}>{intl.formatMessage({ id: 'libraryPlay.places.label' })}</Label>
        <div ref={row} className={styles.row}>
          {places.map((place) => (
            <PlaceChip key={keyOf(place)} place={place} isChosen={isSamePlace(place, chosen)} />
          ))}
        </div>
      </RadioGroup>
      <p id={reasonId} role="status" className={styles.reason}>
        {reason}
      </p>
    </div>
  );
}

function PlaceChip({ place, isChosen }: { readonly place: Place; readonly isChosen: boolean }) {
  const intl = useIntl();
  const { session, light, low } = usePlacePlayback(place.id, place.playback);
  const hue = usePlaceHue(place.id);
  const figure = usePlaceFigure(place.id);
  const isPlaying = session !== undefined && playsIn(session, place);
  const isOff = !place.speakers.some(({ online }) => online);
  const state = isPlaying ? (low ? 'paused' : 'playing') : place.isBusy ? 'inUse' : isOff ? 'off' : 'quiet';
  return (
    <Radio
      value={keyOf(place)}
      className={styles.chip!}
      data-off={isOff || undefined}
      // The chosen chip wears the accent; the others the light of what plays there, or the colour of the place.
      {...(isChosen ? {} : isPlaying ? litProps(light) : hueProps(hue))}
    >
      <EntityIcon kind={place.kind} section={place.kind === 'speaker'} entity={place.entity} size="sm" />
      <span>{place.name}</span>
      {/* The chosen chip is highlighted already. */}
      {isPlaying && figure && !low && !isChosen ? <FigureBars figure={figure} /> : null}
      {state === 'quiet' ? null : (
        <span className={vhStyles.visuallyHidden}>{intl.formatMessage({ id: 'libraryPlay.places.state' }, { state })}</span>
      )}
    </Radio>
  );
}
