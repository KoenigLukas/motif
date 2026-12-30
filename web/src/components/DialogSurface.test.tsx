import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { DialogSurface } from './DialogSurface';

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

// Verifies: NFR-APP-002 (shared glass dialog and sheet surface, ADR 0052 floor)
describe('DialogSurface', () => {
  it('renders a labelled dialog with its content', () => {
    render(
      <DialogSurface isOpen aria-label="Adopt speaker">
        <p>Body</p>
      </DialogSurface>,
    );
    expect(screen.getByRole('dialog', { name: 'Adopt speaker' })).toHaveTextContent('Body');
  });

  it('supports the alertdialog role', () => {
    render(
      <DialogSurface isOpen role="alertdialog" aria-label="Sure?">
        <p>Body</p>
      </DialogSurface>,
    );
    expect(screen.getByRole('alertdialog', { name: 'Sure?' })).toBeInTheDocument();
  });

  // Verifies: NFR-APP-002 (accessibility.md R9)
  it('stands above the keyboard of a phone and shows the field in use there', () => {
    vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(844);
    const view = Object.assign(new EventTarget(), { height: 844, offsetTop: 0, scale: 1 });
    vi.stubGlobal('visualViewport', view);
    const change = (type: 'resize' | 'scroll', next: Partial<{ height: number; offsetTop: number; scale: number }>) => {
      Object.assign(view, next);
      view.dispatchEvent(new Event(type));
    };
    const dialog = (isOpen: boolean) => (
      <DialogSurface isOpen={isOpen} aria-label="Edit speaker">
        <input aria-label="Description" />
      </DialogSurface>
    );
    const { rerender } = render(dialog(true));
    const field = screen.getByLabelText('Description');
    const shown = vi.fn();
    field.scrollIntoView = shown;
    field.focus();
    const overlay = field.closest<HTMLElement>('[class*="overlay"]')!;
    const room = () => ['top', 'bottom', 'height'].map((side) => overlay.style.getPropertyValue(`--motif-room-${side}`));

    // A browser bar that folds away is no keyboard.
    change('resize', { height: 788 });
    expect(overlay).not.toHaveAttribute('data-keyboard');
    expect(shown).not.toHaveBeenCalled();

    change('resize', { height: 500 });
    expect(overlay).toHaveAttribute('data-keyboard');
    expect(room()).toEqual(['0px', '344px', '500px']);
    expect(shown).toHaveBeenCalledWith({ block: 'nearest' });
    // The browser moves the visible part.
    change('scroll', { offsetTop: 100 });
    expect(room()).toEqual(['100px', '244px', '500px']);

    // Zooming in is no keyboard, and neither is a closed one.
    change('resize', { scale: 2 });
    expect(overlay).not.toHaveAttribute('data-keyboard');
    change('resize', { scale: 1, height: 844, offsetTop: 0 });
    expect(room()).toEqual(['', '', '']);

    // A closed dialog listens no more.
    rerender(dialog(false));
    shown.mockClear();
    change('resize', { height: 500 });
    expect(shown).not.toHaveBeenCalled();
  });
});
