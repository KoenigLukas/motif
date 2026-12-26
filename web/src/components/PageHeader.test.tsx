// Verifies: NFR-APP-002, FR-APP-002 (CV.7 page header: optional kicker, h1 stays the focus target)
import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { PageHeader } from './PageHeader';

afterEach(cleanup);

describe('PageHeader', () => {
  it('renders the kicker above the h1 and keeps the h1 focusable', () => {
    render(<PageHeader title="Rooms" kicker="Household" />);
    const heading = screen.getByRole('heading', { level: 1, name: 'Rooms' });
    expect(heading).toHaveAttribute('tabindex', '-1');
    const kicker = screen.getByText('Household');
    expect(kicker.compareDocumentPosition(heading) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  it('renders no kicker by default', () => {
    render(<PageHeader title="Rooms" />);
    expect(screen.queryByText('Household')).not.toBeInTheDocument();
  });
});
