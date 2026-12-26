import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { Pane } from './Pane';
import { Plate } from './Plate';

afterEach(cleanup);

const LIGHT = { ground: 'oklch(0.5 0.1 40)' };

describe('the light of a surface (ADR 0124)', () => {
  // Verifies: FR-APP-016
  it('puts the colour of its light on a pane and a plate, and nothing on a quiet one', () => {
    const lit = (light: typeof LIGHT | null, name: string) => (
      <>
        <Pane light={light} style={{ order: 1 }} data-testid={`${name}-pane`} />
        <Plate light={light} data-testid={`${name}-plate`} />
      </>
    );
    render(<>{lit(LIGHT, 'lit')}{lit(null, 'clear')}</>);
    for (const surface of ['pane', 'plate']) {
      const on = screen.getByTestId(`lit-${surface}`);
      expect(on).toHaveAttribute('data-lit');
      expect(on.style.getPropertyValue('--motif-ground')).toBe(LIGHT.ground);
      const off = screen.getByTestId(`clear-${surface}`);
      expect(off).not.toHaveAttribute('data-lit');
      expect(off.style.getPropertyValue('--motif-ground')).toBe('');
    }
    // The light is added to the caller's own style.
    expect(screen.getByTestId('lit-pane').style.order).toBe('1');
  });

  // Verifies: FR-APP-016
  it('lowers a light that is paused, and never a quiet pane', () => {
    render(<><Pane low light={LIGHT} data-testid="paused" /><Pane low data-testid="quiet" /></>);
    expect(screen.getByTestId('paused')).toHaveAttribute('data-low');
    expect(screen.getByTestId('quiet')).not.toHaveAttribute('data-low');
  });
});
