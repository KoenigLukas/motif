import { useRef, type TouchEvent } from 'react';

interface Pull {
  readonly x: number;
  readonly y: number;
  active: boolean;
  length: number;
}

export interface PullDownOptions {
  /** How far the finger has to pull, in px, before letting go counts. */
  readonly limit: number;
  /** What follows the finger; null: this touch is no pull. */
  readonly moves: (touched: HTMLElement) => HTMLElement | null;
  readonly fades?: boolean;
  /** A pulled surface leaves from where the finger let it go, instead of from its place. */
  readonly staysAway?: boolean;
  readonly onPulled: () => void;
}

export interface PullDown {
  readonly handlers: {
    readonly onTouchStart: (event: TouchEvent<HTMLElement>) => void;
    readonly onTouchMove: (event: TouchEvent<HTMLElement>) => void;
    readonly onTouchEnd: () => void;
    readonly onTouchCancel: () => void;
  };
  /** The last touch moved something: the press that ends it is not a press. */
  readonly wasPull: () => boolean;
}

/** A finger that pulls a surface down to put it away. The touched element needs `touch-action` without pan-y. */
export function usePullDown({ limit, moves, fades = false, staysAway = false, onPulled }: PullDownOptions): PullDown {
  const pull = useRef<Pull | null>(null);
  const moving = useRef<HTMLElement | null>(null);
  const pulled = useRef(false);

  const release = (counts: boolean) => {
    const element = moving.current;
    const far = counts && pull.current?.active === true && pull.current.length > limit;
    pull.current = null;
    moving.current = null;
    if (far) onPulled();
    if (element !== null) {
      if (!(far && staysAway)) element.style.removeProperty('translate');
      element.style.removeProperty('opacity');
      element.removeAttribute('data-pulled');
    }
  };

  return {
    handlers: {
      onTouchStart: (event) => {
        const touch = event.touches.item(0);
        // A second finger ends the pull of the first: what was moved goes back to its place.
        pulled.current = event.touches.length > 1 && pulled.current;
        release(false);
        moving.current = event.touches.length === 1 ? moves(event.currentTarget) : null;
        pull.current =
          touch && moving.current ? { x: touch.clientX, y: touch.clientY, active: false, length: 0 } : null;
      },
      onTouchMove: (event) => {
        const touch = event.touches.item(0);
        const [now, element] = [pull.current, moving.current];
        if (!touch || now === null || element === null) return;
        const down = touch.clientY - now.y;
        if (!now.active && !(down > 12 && down > Math.abs(touch.clientX - now.x) * 1.5)) return;
        now.active = true;
        pulled.current = true;
        now.length = down;
        element.setAttribute('data-pulled', '');
        element.style.translate = `0 ${Math.max(0, down)}px`;
        if (fades) element.style.opacity = String(Math.max(0.3, 1 - Math.max(0, down) / 500));
      },
      onTouchEnd: () => release(true),
      onTouchCancel: () => release(false),
    },
    wasPull: () => pulled.current,
  };
}
