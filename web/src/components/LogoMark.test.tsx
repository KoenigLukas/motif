import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { Gate } from './Gate';
import { LOGO_ROOMS } from './logoArt';
import { LogoMark } from './LogoMark';
import { PageLoading } from './PageLoading';
import { SkeletonBlock, SkeletonList } from './Skeleton';

const balls = (container: HTMLElement) =>
  [...container.querySelectorAll('[data-rolling-ball]')].map((ball) => ball.getAttribute('data-rolling-ball'));

describe('the logo and its ball', () => {
  // Verifies: NFR-APP-002
  it('keeps the drawing away from screen readers and two logos on a page apart', () => {
    const { container } = render(<><LogoMark /><LogoMark state="roll" /></>);
    const logos = [...container.querySelectorAll('svg')];
    expect(logos.map((logo) => [logo.getAttribute('aria-hidden'), logo.getAttribute('data-logo')])).toEqual([['true', 'rest'], ['true', 'roll']]);
    const ids = [...container.querySelectorAll('[id]')].map((element) => element.id);
    expect(new Set(ids).size).toBe(ids.length);
    expect(container.querySelectorAll('clipPath path')).toHaveLength(2 * LOGO_ROOMS.length);
  });

  // Verifies: NFR-APP-002 (A21: nothing loads before the sign-in, so the ball comes to rest)
  it('rolls in once before the sign-in', () => {
    const { container } = render(<Gate title="Sign in" />);
    expect(container.querySelector('[data-logo]')).toHaveAttribute('data-logo', 'arrive');
  });

  // Verifies: FR-APP-006
  it('says in words that a page loads while the ball rolls', () => {
    const { container } = render(<PageLoading />);
    expect(screen.getByRole('status')).not.toBeEmptyDOMElement();
    expect(container.querySelector('[data-logo]')).toHaveAttribute('data-logo', 'roll');
    expect(container.querySelector('[aria-busy="true"]')).not.toBeNull();
  });
});

describe('the ball in what loads', () => {
  // Verifies: FR-APP-006
  it('gives every row of a loading list its place on the way of one ball', () => {
    const { container } = render(<SkeletonList rows={3} statusText="Loading." />);
    expect(balls(container)).toEqual(['0', '1', '2']);
  });

  // Verifies: FR-APP-006
  it('rolls through the logo while a page of one picture loads', () => {
    const { container } = render(<SkeletonList shape="page" statusText="Loading the house." />);
    expect(container.querySelector('[data-logo]')).toHaveAttribute('data-logo', 'roll');
    expect(balls(container)).toEqual([]);
  });

  // Verifies: NFR-APP-002
  it('leaves a block without a picture without a ball', () => {
    const { container } = render(<SkeletonBlock width="long" />);
    expect(balls(container)).toEqual([]);
  });
});
