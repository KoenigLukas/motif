import { renderHook } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { usePageTitle } from './usePageTitle';

describe('usePageTitle', () => {
  it('sets the document title and follows a change', () => {
    document.title = 'Shell';
    const { rerender } = renderHook(({ title }) => usePageTitle(title), { initialProps: { title: 'Patio - motif' } });
    expect(document.title).toBe('Patio - motif');
    rerender({ title: 'Page not found - motif' });
    expect(document.title).toBe('Page not found - motif');
  });

  it('leaves the title as it is while the title is null', () => {
    document.title = 'Shell';
    renderHook(() => usePageTitle(null));
    expect(document.title).toBe('Shell');
  });
});
