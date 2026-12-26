import { cleanup, render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { Gate } from './Gate';

describe('Wordmark before the sign-in', () => {
  // Verifies: FR-APP-001
  it('names motif once: as the wordmark, or as the title that already says it', () => {
    render(<Gate title="Sign in" />);
    expect(screen.getByRole('img', { name: 'motif' })).toBeInTheDocument();
    cleanup();

    render(<Gate title="Welcome to motif" />);
    expect(screen.queryByRole('img', { name: 'motif' })).toBeNull();
    expect(screen.getByRole('heading', { level: 1, name: 'Welcome to motif' })).toBeInTheDocument();
  });
});
