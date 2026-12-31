import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { http, HttpResponse } from 'msw';
import { describe, expect, it } from 'vitest';
import { mockServerLifecycle, renderPage, WAIT } from '../../test/mockApp';
import { AdminLogsPage } from './AdminLogsPage';

const { server } = mockServerLifecycle('rooms-admin');
const open = (query = '') => renderPage(`/admin/monitoring/logs${query}`, { '/admin/monitoring/logs': <AdminLogsPage /> });
const list = () => screen.findByRole('list', { name: 'Logs' }, WAIT);

describe('Logs page', { timeout: 30_000 }, () => {
  // Verifies: FR-OPS-008
  it('shows all parts in one list, searches it, and turns its pages', async () => {
    const user = userEvent.setup();
    open();
    expect((await within(await list()).findAllByText('session started')).length).toBeGreaterThan(5);
    expect(within(await list()).queryByText('request')).not.toBeInTheDocument(); // a detail, not shown at first
    expect(screen.getByRole('button', { name: 'Newer lines' })).toBeDisabled();
    await user.click(screen.getByRole('button', { name: 'Older lines' }));
    expect(await screen.findByText('Page 2')).toBeInTheDocument();
    expect(screen.queryByRole('switch', { name: 'New lines appear on their own' })).not.toBeInTheDocument();
    await user.click(await screen.findByRole('button', { name: 'Newer lines' }));
    expect(await screen.findByText('Page 1')).toBeInTheDocument();
    await user.type(screen.getByRole('searchbox', { name: 'Search the logs' }), 'CHECKPOINT');
    await waitFor(async () => expect(within(await list()).queryByText('session started')).not.toBeInTheDocument(), WAIT);
    expect((await list()).querySelector('mark')).toHaveTextContent('checkpoint');
  });

  // Verifies: FR-OPS-008
  it('opens the lines up to the time of a bar, and goes back to the newest', async () => {
    const user = userEvent.setup();
    open('?level=error&range=hour');
    expect((await within(await list()).findAllByText('sound card lost')).length).toBeGreaterThan(0);
    (await screen.findByRole('slider', { name: 'Over time' }, WAIT)).focus();
    await user.keyboard('{Home}{Enter}');
    expect(await screen.findByText(/^Lines up to/, undefined, WAIT)).toBeInTheDocument();
    screen.getByRole('slider', { name: 'Over time' }).focus();
    await user.keyboard('{Home}{Enter}'); // the same bar again
    expect(await screen.findByRole('switch', { name: 'New lines appear on their own' }, WAIT)).toBeChecked();
  });

  // Verifies: FR-OPS-008
  it('shows the lines of one part, takes that back when it is pressed again, and resets every filter', async () => {
    const user = userEvent.setup();
    open('?range=hour&search=lost');
    const audio = await screen.findByRole('radio', { name: /^Audio: \d+ warnings$/ }, WAIT);
    await user.click(audio);
    expect(await screen.findByRole('radio', { name: /^Audio/ })).toBeChecked();
    expect(screen.getAllByRole('radio', { name: /: \d+ (warnings|errors)$/ }).length).toBeGreaterThan(1); // the others stay
    await user.click(screen.getByRole('radio', { name: /^Audio/ }));
    await waitFor(() => expect(screen.getByRole('radio', { name: /^Audio/ })).not.toBeChecked(), WAIT);
    expect(screen.getByRole('searchbox', { name: 'Search the logs' })).toHaveValue('lost');
    await user.click(screen.getByRole('button', { name: 'Reset filters' }));
    await waitFor(() => expect(screen.getByRole('searchbox', { name: 'Search the logs' })).toHaveValue(''), WAIT);
    expect(screen.queryByRole('button', { name: 'Reset filters' })).not.toBeInTheDocument();
  });

  /** A store that gets another line with each answer. */
  const growing = (wait?: () => Promise<unknown>) => {
    const asked = { times: 0 };
    server.use(
      http.get('*/admin/logs', async () => {
        asked.times += 1;
        const newest = asked.times;
        await wait?.();
        const items = Array.from({ length: 30 }, (_, i) => new Date(Date.UTC(2026, 11, 30, 12, 0, 30 + newest - i)).toISOString())
          .map((at, i) => ({ cursor: at, at, source: 'server' as const, level: 'info' as const, text: `line ${newest - i}` }));
        return HttpResponse.json({ available: true, more: true, items });
      }),
    );
    return asked;
  };
  const again = () => document.dispatchEvent(new Event('visibilitychange'));
  const scrollTo = async (top: number) => {
    const box = (await list()).parentElement!;
    box.scrollTop = top;
    fireEvent.scroll(box);
  };

  // Verifies: FR-OPS-008
  it('keeps the lines somebody reads further down, counts the new ones, and leads back to them', async () => {
    const user = userEvent.setup();
    growing();
    open();
    expect(await screen.findByText('line 1', undefined, WAIT)).toBeInTheDocument();
    await scrollTo(200);
    expect(await screen.findByText('Waits while you read further down')).toBeInTheDocument();
    again();
    const button = await screen.findByRole('button', { name: 'One new line' }, WAIT);
    expect(screen.queryByText('line 2')).not.toBeInTheDocument();
    await user.click(button);
    expect(await screen.findByText('line 2')).toBeInTheDocument();
    expect((await list()).parentElement).toHaveFocus();
    expect((await list()).parentElement!.scrollTop).toBe(0);
    expect(screen.queryByText('Waits while you read further down')).not.toBeInTheDocument();
    await scrollTo(10); // a touch of the wheel is no reading
    again();
    expect(await screen.findByText('line 3', undefined, WAIT)).toBeInTheDocument();
  });

  // Verifies: FR-OPS-008
  it('shows new lines again after a look at an older page', async () => {
    const user = userEvent.setup();
    growing();
    open();
    await scrollTo(200);
    await user.click(await screen.findByRole('button', { name: 'Older lines' }));
    await user.click(await screen.findByRole('button', { name: 'Newer lines' }));
    expect(await screen.findByRole('switch', { name: 'New lines appear on their own' })).toBeChecked();
    expect(screen.queryByText('Waits while you read further down')).not.toBeInTheDocument();
  });

  // Verifies: FR-OPS-008
  it('waits for a slow answer instead of asking again', async () => {
    let answer = () => {};
    let isSlow = false;
    const asked = growing(() => (isSlow ? new Promise<void>((resolve) => { answer = resolve; }) : Promise.resolve()));
    open();
    expect(await screen.findByText('line 1', undefined, WAIT)).toBeInTheDocument();
    isSlow = true;
    again();
    await waitFor(() => expect(asked.times).toBe(2));
    again();
    again();
    answer();
    expect(await screen.findByText('line 2', undefined, WAIT)).toBeInTheDocument();
    expect(asked.times).toBe(2);
  });

  // Verifies: FR-OPS-008, FR-APP-015
  it('shows foreign text as text, and says when there are no collected logs', async () => {
    const at = new Date().toISOString();
    let available = true;
    server.use(
      http.get('*/admin/logs', () =>
        HttpResponse.json({ available, more: false, items: available ? [{ cursor: at, at, source: 'audio', level: 'info', text: '<img src=x onerror=alert(1)>' }] : [] }),
      ),
    );
    open();
    expect(await screen.findByText('<img src=x onerror=alert(1)>', undefined, WAIT)).toBeInTheDocument();
    available = false;
    document.dispatchEvent(new Event('visibilitychange'));
    expect(await screen.findByText(/^The logs can't be read here right now/, undefined, WAIT)).toBeInTheDocument();
  });
});
