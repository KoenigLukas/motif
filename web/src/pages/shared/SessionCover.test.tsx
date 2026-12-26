import { fireEvent, render } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import type { PlaybackSession } from '../../api';
import { KITCHEN_PLAYBACK_SESSION, PATIO_FILE_SESSION } from '../../mock/scenarios';
import { placeHue } from '../../theme/light/placeColour';
import { SessionCover } from './SessionCover';

const seam = vi.hoisted(() => ({ url: null as string | null }));
vi.mock('../../components/sessionCover', () => ({ sessionCoverUrl: () => seam.url }));

const draw = (session: PlaybackSession) => render(<SessionCover session={session} />);

describe('SessionCover', () => {
  // Verifies: FR-APP-016, FR-AUDIO-021
  it('draws the cover sessionCoverUrl gives for a playback without a file, else the hills of its place', () => {
    seam.url = '/covers/phone';
    const { container, rerender } = draw(KITCHEN_PLAYBACK_SESSION);
    expect(KITCHEN_PLAYBACK_SESSION.file).toBeUndefined();
    const image = container.querySelector('img')!;
    expect(image).toHaveAttribute('src', '/covers/phone');
    // An image that cannot be read counts as none.
    fireEvent.error(image);
    expect(container.querySelector('img')).toBeNull();
    expect(container.querySelector('[data-place-hills]')).not.toBeNull();
    // A file says nothing either: only the seam does.
    seam.url = null;
    rerender(<SessionCover session={PATIO_FILE_SESSION} />);
    expect(container.querySelector('img')).toBeNull();
    expect(container.querySelector('[data-place-hills]')).not.toBeNull();
  });

  // Verifies: FR-APP-016
  it('rests its hills unless told to move, and keeps the symbol where there is no place', () => {
    const symbol = <i data-testid="symbol" />;
    const { container, queryByTestId, rerender } = render(<SessionCover session={undefined} placeId="kitchen" symbol={symbol} />);
    const hills = container.querySelector('[data-place-hills]')!;
    expect(hills).not.toHaveAttribute('data-active');
    expect(queryByTestId('symbol')).toBeNull();
    rerender(<SessionCover session={undefined} placeId="kitchen" moving />);
    expect(hills).toHaveAttribute('data-active');
    rerender(<SessionCover session={undefined} symbol={symbol} />);
    expect(container.querySelector('[data-place-hills]')).toBeNull();
    expect(queryByTestId('symbol')).not.toBeNull();
  });

  // Verifies: FR-APP-016
  it('wears the colour of its place, and gray for none', () => {
    const { container, rerender } = render(<SessionCover session={undefined} placeId="kitchen" symbol={null} />);
    const art = container.querySelector('[data-session-cover]') as HTMLElement;
    expect(art).toHaveAttribute('data-hue');
    expect(art.style.getPropertyValue('--motif-hue')).toBe(String(placeHue('kitchen', [])));
    rerender(<SessionCover session={undefined} symbol={null} />);
    expect(art).not.toHaveAttribute('data-hue');
  });
});
