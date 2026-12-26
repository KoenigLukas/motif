import { render } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { PlaceHills } from './PlaceHills';

describe('PlaceHills (ADR 0144)', () => {
  // Verifies: FR-APP-016
  it('draws the figure in front, the reversed one behind it, and the ball on each note', () => {
    const { container, rerender } = render(<PlaceHills figure={[0, 3, 4, 2, 3]} />);
    const paths = () => [...container.querySelectorAll('path')].map((path) => path.getAttribute('d'));
    const [back, front] = paths();
    expect(front).toBe(
      'M-6 100L-6 76.5C2 76.5,2 72.5,10 72.5C20 72.5,20 39.5,30 39.5C40 39.5,40 28.5,50 28.5' +
        'C60 28.5,60 50.5,70 50.5C80 50.5,80 39.5,90 39.5C98 39.5,98 43.5,106 43.5L106 100Z',
    );
    const ball = container.querySelector('circle')!;
    expect(ball.style.getPropertyValue('--note-0')).toBe('translate(10px, 72.0px)');
    expect(ball.style.getPropertyValue('--note-2')).toBe('translate(50px, 36.8px)');
    rerender(<PlaceHills figure={[3, 2, 4, 3, 0]} />);
    expect(paths()).toEqual([front, back]);
  });

  // Verifies: FR-APP-016, NFR-APP-002
  it('moves only when told to and is hidden from assistive technology', () => {
    const { container, rerender } = render(<PlaceHills figure={[0, 3, 4, 2, 3]} />);
    const hills = container.querySelector('svg')!;
    expect(hills).toHaveAttribute('aria-hidden', 'true');
    expect(hills).not.toHaveAttribute('data-active');
    rerender(<PlaceHills figure={[0, 3, 4, 2, 3]} moving />);
    expect(hills).toHaveAttribute('data-active');
  });
});
