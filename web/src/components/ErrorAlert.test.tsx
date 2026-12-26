import { createRef } from 'react';
import { cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { apiErrorTexts, normalizeHttpError, normalizeNetworkError } from '../errors';
import { EN, en, errMessage } from '../test/englishText';
import { AdminErrorAlert } from '../pages/admin/adminShared';
import { SubmitErrorAlert } from '../pages/account/AccountLayout';
import { ErrorAlert } from './ErrorAlert';

const forbidden = normalizeHttpError({
  status: 403,
  body: { error: { code: 'forbidden', message: 'x' } },
});
const network = normalizeNetworkError();

describe('ErrorAlert (the one alert for a refused or failed operation)', () => {
  afterEach(cleanup);

  // Verifies: NFR-APP-002
  it('shows the catalogue message, recovery and a collapsed Details line, with Retry and Dismiss', async () => {
    const user = userEvent.setup();
    const onRetry = vi.fn();
    const onDismiss = vi.fn();
    render(<ErrorAlert error={forbidden} onRetry={onRetry} onDismiss={onDismiss} />);

    expect(screen.getByRole('alert')).toHaveTextContent(errMessage('forbidden'));
    expect(screen.getByText(apiErrorTexts(EN, forbidden).recovery ?? '')).toBeInTheDocument();
    expect(screen.getByText('Details')).toBeInTheDocument();
    expect(screen.getByText('Code: forbidden')).toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Retry' }));
    await user.click(screen.getByRole('button', { name: en('components.alert.dismiss') }));
    expect(onRetry).toHaveBeenCalledTimes(1);
    expect(onDismiss).toHaveBeenCalledTimes(1);
  });

  it('keeps the recovery text of a network failure by default (the administration rule)', () => {
    const recovery = apiErrorTexts(EN, network).recovery;
    expect(recovery).toBeTruthy();
    render(<ErrorAlert error={network} />);
    expect(screen.getByText(recovery ?? '')).toBeInTheDocument();
  });

  it('drops the recovery text for a network failure under the "unlessTitleOrNetwork" rule (the profile rule)', () => {
    const recovery = apiErrorTexts(EN, network).recovery;
    render(<ErrorAlert error={network} recovery="unlessTitleOrNetwork" />);
    expect(screen.getByRole('alert')).toHaveTextContent(apiErrorTexts(EN, network).message);
    expect(screen.queryByText(recovery ?? '')).not.toBeInTheDocument();
  });

  it('drops the recovery text under either rule when a title replaces the message', () => {
    const recovery = apiErrorTexts(EN, forbidden).recovery ?? '';
    for (const rule of ['unlessTitle', 'unlessTitleOrNetwork'] as const) {
      const { unmount } = render(<ErrorAlert error={forbidden} title="That session has ended." recovery={rule} />);
      expect(screen.getByRole('alert')).toHaveTextContent('That session has ended.');
      expect(screen.queryByText(recovery)).not.toBeInTheDocument();
      unmount();
    }
  });

  it('shows an explicit body instead of the recovery text, and a focusable wrapper on request', () => {
    const ref = createRef<HTMLDivElement>();
    render(<ErrorAlert ref={ref} focusable error={forbidden} title="Title" body="Own body" variant="info" />);
    expect(screen.getByText('Own body')).toBeInTheDocument();
    expect(screen.getByRole('status')).toBeInTheDocument();
    expect(ref.current).toHaveAttribute('tabindex', '-1');
    expect(ref.current).toContainElement(screen.getByRole('status'));
  });

  it('keeps the catalogue recovery text in SubmitErrorAlert when only a title overrides the message', () => {
    const recovery = apiErrorTexts(EN, forbidden).recovery ?? '';
    expect(recovery).not.toBe('');
    render(<SubmitErrorAlert error={forbidden} title="That session has ended." />);
    expect(screen.getByRole('alert')).toHaveTextContent('That session has ended.');
    expect(screen.getByText(recovery)).toBeInTheDocument();
  });

  it('shows no recovery text in AdminErrorAlert when a message replaces the catalogue message', () => {
    const recovery = apiErrorTexts(EN, forbidden).recovery ?? '';
    render(<AdminErrorAlert error={forbidden} message="Could not load the user group." />);
    expect(screen.getByRole('alert')).toHaveTextContent('Could not load the user group.');
    expect(screen.queryByText(recovery)).not.toBeInTheDocument();
  });
});
