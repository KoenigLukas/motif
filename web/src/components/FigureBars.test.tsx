import { render } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { FigureBars } from './FigureBars';

describe('FigureBars (ADR 0144)', () => {
  // Verifies: FR-APP-016, NFR-APP-002
  it('draws one bar per note on a common foot, lit in turn only while moving', () => {
    const { container, rerender } = render(<FigureBars figure={[0, 3, 4, 2, 1]} />);
    const mark = container.querySelector('svg')!;
    const bars = [...mark.querySelectorAll('rect')].map((bar) => [Number(bar.getAttribute('y')), Number(bar.getAttribute('height'))]);
    expect(bars.map(([, height]) => height)).toEqual([22, 58, 70, 46, 34]);
    expect(new Set(bars.map(([y, height]) => y! + height!))).toEqual(new Set([72]));
    expect(mark).toHaveAttribute('aria-hidden', 'true');
    expect(mark).not.toHaveAttribute('data-active');
    rerender(<FigureBars figure={[0, 3, 4, 2, 1]} moving />);
    expect(mark).toHaveAttribute('data-active');
  });
});
