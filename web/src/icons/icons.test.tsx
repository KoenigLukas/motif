import { cleanup, render } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import iconLicense from './LICENSE?raw';
import {
  AlertErrorIcon,
  AlertInfoIcon,
  AlertSuccessIcon,
  AlertWarningIcon,
  ClockIcon,
  Icon,
  InUseIcon,
  OfflineIcon,
  OnlineIcon,
  PlayingIcon,
  SpeakerIcon,
  TimerOffIcon,
} from './index';

describe('Lucide inline SVG icons', () => {
  afterEach(() => {
    cleanup();
  });
  // Verifies: CON-APP-001
  it('keeps the Lucide ISC license notice attributing Lucide Contributors and ADR 0032', () => {
    expect(iconLicense).toContain('ISC License');
    expect(iconLicense).toContain('Lucide Contributors');
    expect(iconLicense).toContain('ADR 0032');
    expect(iconLicense).not.toMatch(/https?:\/\//i);
  });

  // Verifies: NFR-APP-002
  it('renders decorative SVGs with aria-hidden, focusable=false, currentColor, and size tokens', () => {
    const { container, rerender } = render(<Icon size="sm"><path d="M0 0h24" /></Icon>);
    let svg = container.querySelector('svg');
    expect(svg).not.toBeNull();
    expect(svg).toHaveAttribute('aria-hidden', 'true');
    expect(svg).toHaveAttribute('focusable', 'false');
    expect(svg).toHaveAttribute('stroke', 'currentColor');
    expect(svg).toHaveAttribute('fill', 'none');
    expect(svg).toHaveAttribute('stroke-width', '2');
    expect(svg).toHaveAttribute('width', '16');
    expect(svg).toHaveAttribute('height', '16');

    rerender(<Icon size="md"><path d="M0 0h24" /></Icon>);
    svg = container.querySelector('svg');
    expect(svg).toHaveAttribute('width', '24');
    expect(svg).toHaveAttribute('height', '24');

    rerender(<Icon size="lg"><path d="M0 0h24" /></Icon>);
    svg = container.querySelector('svg');
    expect(svg).toHaveAttribute('width', '48');
    expect(svg).toHaveAttribute('height', '48');
  });

  // Verifies: NFR-APP-002
  it('removes aria-hidden when an accessible label is explicitly provided', () => {
    const { container } = render(
      <SpeakerIcon aria-label="Kitchen speaker" />,
    );
    const svg = container.querySelector('svg');
    expect(svg).not.toHaveAttribute('aria-hidden');
    expect(svg).toHaveAttribute('aria-label', 'Kitchen speaker');
  });

  // Verifies: NFR-APP-002
  it('gives every status icon a distinct SVG shape (A20)', () => {
    const statusIcons = [
      OnlineIcon,
      OfflineIcon,
      PlayingIcon,
      InUseIcon,
      ClockIcon,
      AlertErrorIcon,
      AlertWarningIcon,
      AlertInfoIcon,
      AlertSuccessIcon,
      TimerOffIcon,
    ];

    const shapes = statusIcons.map((Component) => {
      const { container } = render(<Component />);
      return container.querySelector('svg')?.innerHTML ?? '';
    });

    expect(new Set(shapes).size).toBe(statusIcons.length);
  });
});
