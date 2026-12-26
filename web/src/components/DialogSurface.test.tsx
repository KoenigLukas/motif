import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { DialogSurface } from './DialogSurface';

afterEach(cleanup);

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
});
