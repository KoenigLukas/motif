import { cleanup, renderHook } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import type { Light } from '../bounds';
import { usePageLight } from './usePageLight';

const light = (ground: string) => ({ ground }) as Light;
const root = document.documentElement;

afterEach(cleanup);

describe('usePageLight', () => {
  // Verifies: FR-APP-016
  it('gives the root the light of the page, follows a change and takes it back', () => {
    const { rerender, unmount } = renderHook(({ of }: { of: Light | null }) => usePageLight(of), {
      initialProps: { of: light('oklch(0.5 0.1 60)') as Light | null },
    });
    expect(root).toHaveAttribute('data-page-lit');
    expect(root.style.getPropertyValue('--motif-page-ground')).toBe('oklch(0.5 0.1 60)');
    rerender({ of: light('oklch(0.5 0.1 200)') });
    expect(root.style.getPropertyValue('--motif-page-ground')).toBe('oklch(0.5 0.1 200)');
    rerender({ of: null });
    expect(root).not.toHaveAttribute('data-page-lit');
    rerender({ of: light('oklch(0.5 0.1 60)') });
    unmount();
    expect(root).not.toHaveAttribute('data-page-lit');
    expect(root.style.getPropertyValue('--motif-page-ground')).toBe('');
  });
});
