import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { KITCHEN_PLAYBACK_SESSION, MOCK_IDS } from '../mock/scenarios';
import { CoverImage, coverUrl } from './CoverImage';
import { sessionCoverUrl } from './sessionCover';

afterEach(cleanup);

describe('CoverImage', () => {
  // Verifies: FR-AUDIO-021
  it('shows the placeholder and makes no image request without an itemId', () => {
    const { container } = render(<CoverImage libraryId="lib1" size={40} />);
    expect(container.querySelector('img')).toBeNull();
    expect(container.querySelector('[data-cover="placeholder"]')).not.toBeNull();
  });

  // Verifies: FR-AUDIO-021
  it('builds the URL from the library and item IDs, encoded, with fixed size and lazy loading', () => {
    const { container } = render(<CoverImage libraryId="lib 1" itemId="it/2" size={96} />);
    const img = container.querySelector('img')!;
    expect(img.getAttribute('src')).toBe('/api/v1/libraries/lib%201/covers/it%2F2?size=small');
    // A large cover asks for the stored picture; a phone's cover has no size at all.
    expect(coverUrl('lib 1', 'it/2', 'full')).toBe('/api/v1/libraries/lib%201/covers/it%2F2');
    const phone = { ...KITCHEN_PLAYBACK_SESSION, bluetoothTrack: { title: 'Glass Harbour', coverId: MOCK_IDS.kitchenCover } };
    expect(sessionCoverUrl(phone)).toBe(`/api/v1/playback/sessions/${phone.id}/covers/${MOCK_IDS.kitchenCover}`);
    expect(img).toHaveAttribute('width', '96');
    expect(img).toHaveAttribute('height', '96');
    expect(img).toHaveAttribute('loading', 'lazy');
    expect(img).toHaveAttribute('decoding', 'async');
  });

  // Verifies: FR-AUDIO-021
  it('falls back to the placeholder when the image fails, and tries again for another item', () => {
    const { container, rerender } = render(<CoverImage libraryId="lib1" itemId="a" size={40} />);
    fireEvent.error(container.querySelector('img')!);
    expect(container.querySelector('img')).toBeNull();
    expect(container.querySelector('[data-cover="placeholder"]')).not.toBeNull();
    rerender(<CoverImage libraryId="lib1" itemId="b" size={40} />);
    expect(container.querySelector('img')).not.toBeNull();
  });

  // Verifies: FR-AUDIO-021
  it('is decorative by default and names the cover when an alt is given', () => {
    const { container, rerender } = render(<CoverImage libraryId="lib1" itemId="a" size={40} />);
    expect(container.querySelector('img')).toHaveAttribute('alt', '');
    rerender(<CoverImage libraryId="lib1" itemId="a" size={40} alt="Cover of Album" />);
    expect(screen.getByAltText('Cover of Album')).toBeInTheDocument();
    rerender(<CoverImage libraryId="lib1" size={40} alt="No cover" />);
    expect(screen.getByRole('img', { name: 'No cover' })).toBeInTheDocument();
  });
});
