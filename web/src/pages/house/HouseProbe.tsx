import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import { PlaceHills, sessionCoverUrl } from '../../components';
import { useMediaQuery } from '../../hooks/useMediaQuery';
import { hueProps, litProps, usePlaceFigure, usePlaceHue } from '../../theme';
import { useColorChoice } from '../../theme/colorScheme';
import { sessionWave } from '../playback/playbackPresentation';
import { usePlacePlayback } from '../shared/usePlacePlayback';
import { usePlaceState, type HomePlace } from '../shared/usePlaceState';
import { depthOf, groundOf, hillsPicture } from './houseColours';
import type { Look, Scheme } from './HouseView';
import styles from './House.module.css';

/** Changes with everything that gives the style sheet other colours. */
export function useSchemeKey(): string {
  const choice = useColorChoice();
  const dark = useMediaQuery('(prefers-color-scheme: dark)');
  const strong = useMediaQuery('(prefers-contrast: more)');
  const forced = useMediaQuery('(forced-colors: active)');
  return [choice, dark, strong, forced].join();
}

/** The colours that belong to no room. */
export function SchemeProbe({ schemeKey, onScheme }: { readonly schemeKey: string; readonly onScheme: (scheme: Scheme) => void }) {
  const boxRef = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const [plate, plateSide, wall, wallTop, ring, shade] = [...boxRef.current!.children] as unknown as [Element, Element, Element, Element, Element, Element];
    onScheme({
      plate: groundOf(plate),
      plateSide: groundOf(plateSide),
      wall: groundOf(wall),
      wallTop: groundOf(wallTop),
      ring: groundOf(ring),
      shade: depthOf(shade),
    });
  }, [schemeKey, onScheme]);
  return (
    <div ref={boxRef} hidden>
      <i className={styles.plate} />
      <i className={styles.plateSide} />
      <i className={styles.wall} />
      <i className={styles.wallTop} />
      <i className={styles.ring} />
      <i className={styles.shade} />
    </div>
  );
}

/** The cover behind a URL once it is loaded; null without one, or when it cannot be shown. */
function useCover(url: string | null): { readonly url: string; readonly image: HTMLImageElement } | null {
  const [cover, setCover] = useState<{ readonly url: string; readonly image: HTMLImageElement } | null>(null);
  useEffect(() => {
    if (url === null) return undefined;
    let isWanted = true;
    const image = new Image();
    image.decoding = 'async';
    image.src = url;
    image.decode().then(
      () => isWanted && setCover({ url, image }),
      () => undefined,
    );
    return () => {
      isWanted = false;
    };
  }, [url]);
  return cover?.url === url ? cover : null;
}

export interface PlaceProbeProps {
  readonly place: HomePlace;
  readonly schemeKey: string;
  readonly onLook: (placeId: string, look: Look | null) => void;
}

/**
 * What a place wears in the house, worked out as everywhere in the app: its own colour, and the light and cover of
 * what plays in all of it. Nothing to see: the elements only wear the names of the style sheet, to be read.
 */
export function PlaceProbe({ place, schemeKey, onLook }: PlaceProbeProps) {
  const { id } = place;
  const state = usePlaceState(place);
  const music = state.kind === 'own' ? state.session : state.kind === 'guest' ? state.worn : undefined;
  const { light, low } = usePlacePlayback(id, music ? { state: 'playing', sessionId: music.id } : null);
  const hue = usePlaceHue(id);
  const originHue = usePlaceHue(music?.origin.id ?? id);
  const figure = usePlaceFigure(music?.origin.id ?? id);
  const coverUrl = music ? sessionCoverUrl(music) : null;
  const cover = useCover(coverUrl);
  const isMoving = music !== undefined && sessionWave(music) === 'moving';
  const isPlaying = music !== undefined && light !== null;
  const boxRef = useRef<HTMLDivElement>(null);
  const pictureKey = cover?.url ?? `hills ${figure?.join('') ?? ''} ${originHue ?? ''} ${schemeKey}`;
  const ground = light?.ground;

  useLayoutEffect(() => {
    const box = boxRef.current!;
    const [floor, body, cone, rim, lamp, litCone, litBody] = [...box.querySelectorAll('i')] as unknown as [Element, Element, Element, Element, Element, Element, Element];
    const svg = box.querySelector('svg');
    const source = cover?.image ?? (isPlaying && svg ? hillsPicture(svg) : null);
    onLook(id, {
      floor: groundOf(floor),
      body: groundOf(body),
      cone: groundOf(cone),
      rim: groundOf(rim),
      lit: groundOf(lamp),
      litCone: groundOf(litCone),
      litBody: groundOf(litBody),
      play: isPlaying ? (low ? 0.45 : 1) : 0,
      moves: isPlaying && isMoving,
      picture: isPlaying && source ? { key: pictureKey, source, corner: cover ? 0.03 : 0.1 } : null,
    });
  }, [id, hue, ground, low, isPlaying, isMoving, cover, pictureKey, onLook]);
  useEffect(() => () => onLook(id, null), [id, onLook]);

  return (
    <div ref={boxRef} hidden className={styles.probe} {...hueProps(hue)}>
      <i className={styles.floor} />
      <i className={styles.cabinetSide} />
      <i className={styles.cone} />
      <i className={styles.rim} />
      <span {...litProps(light)}>
        <i className={styles.lamp} />
        <i className={styles.litCone} />
        <i className={styles.litSide} />
      </span>
      {figure ? <span {...hueProps(originHue)}><PlaceHills figure={figure} /></span> : null}
    </div>
  );
}
