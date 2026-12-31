import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http } from 'msw';
import { describe, expect, it } from 'vitest';
import { createErrorResponse } from '../../mock/routes/common';
import { mockServerLifecycle, renderPage, WAIT } from '../../test/mockApp';
import { AdminMonitoringPage } from './AdminMonitoringPage';

const { server } = mockServerLifecycle('rooms-admin');

describe('System status page', { timeout: 30_000 }, () => {
  // Verifies: FR-OPS-008
  it('says that all is well, shows the course of a chosen range and reads a chart by keyboard', async () => {
    const user = userEvent.setup();
    renderPage('/admin/monitoring', { '/admin/monitoring': <AdminMonitoringPage /> });
    expect(await screen.findByText('Everything is running.', undefined, WAIT)).toBeInTheDocument();
    // The second speaker was away for a while; its name opens its own lines.
    expect(screen.getByText('95%')).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Kitchen' })).toHaveAttribute('href', expect.stringContaining('/admin/monitoring/logs?range=hour&speaker='));
    const memory = screen.getByRole('slider', { name: 'Memory of the server' });
    expect(memory).toHaveAttribute('aria-valuemax', '60');
    await user.click(screen.getByRole('radio', { name: 'Week' }));
    await waitFor(() => expect(screen.getByRole('slider', { name: 'Memory of the server' })).toHaveAttribute('aria-valuemax', '84'), WAIT);
    screen.getByRole('slider', { name: 'Memory of the server' }).focus();
    await user.keyboard('{Home}');
    expect(screen.getByRole('slider', { name: 'Memory of the server' })).toHaveAttribute('aria-valuetext', expect.stringMatching(/: 48 MB$/));
  });

  // Verifies: FR-OPS-008
  it('keeps the values and says what is wrong when a later read fails', async () => {
    renderPage('/admin/monitoring', { '/admin/monitoring': <AdminMonitoringPage /> });
    expect(await screen.findByText('Everything is running.', undefined, WAIT)).toBeInTheDocument();
    server.use(http.get('*/admin/monitoring', () => createErrorResponse('internal_error')));
    document.dispatchEvent(new Event('visibilitychange'));
    expect(await screen.findByText("The current status couldn't be read.", undefined, WAIT)).toBeInTheDocument();
    expect(screen.getByText(/^The values below are from/)).toBeInTheDocument();
    expect(screen.getByText('3 of 3 online')).toBeInTheDocument();
  });
});
