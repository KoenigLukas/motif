import { cleanup, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useEffect, useState, type ReactNode } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { normalizeHttpError, normalizeNetworkError } from '../errors';
import { failures } from '../test/mockApp';
import { DialogSurface, ErrorAlert, Message, MessagePlaceProvider, ToastProvider, useToast } from './index';

afterEach(cleanup);

/** A page of the shell: its failures go to the row of messages. */
function Shell({ children }: { readonly children: ReactNode }) {
  return (
    <ToastProvider>
      <main>
        <h1 tabIndex={-1}>Page</h1>
        <MessagePlaceProvider value="row">{children}</MessagePlaceProvider>
      </main>
    </ToastProvider>
  );
}

const main = () => within(screen.getByRole('main'));
const row = () => within(document.querySelector<HTMLElement>('[data-messages]')!);

describe('Failures as messages (D-277)', () => {
  // Verifies: FR-APP-006, NFR-APP-002
  it('tells a failure in the row of messages until it is closed, and again only with other words', async () => {
    const user = userEvent.setup();
    const onDismiss = vi.fn();
    const page = (title: string, label = 'Retry') => (
      <Shell>
        <Message variant="danger" title={title} action={{ label, onPress: () => undefined }} onDismiss={onDismiss} />
      </Shell>
    );
    const { rerender } = render(page('Not saved.'));
    expect(row().getByText('Not saved.')).toBeInTheDocument();
    expect(main().queryByText('Not saved.')).toBeNull();
    await user.click(row().getByRole('button', { name: 'Dismiss notification' }));
    expect(onDismiss).toHaveBeenCalledTimes(1);
    expect(failures()).toHaveLength(0);
    rerender(page('Not saved.', 'Try again'));
    expect(failures()).toHaveLength(0);
    rerender(page('Not deleted.', 'Try again'));
    expect(row().getByText('Not deleted.')).toBeInTheDocument();
    rerender(<Shell>{null}</Shell>);
    expect(failures()).toHaveLength(0);
    expect(onDismiss).toHaveBeenCalledTimes(1);
  });

  // Verifies: FR-APP-006
  it('tells a lost connection once, however many requests failed, and Retry repeats each', async () => {
    const user = userEvent.setup();
    const retries = [vi.fn(), vi.fn()];
    render(
      <Shell>
        <ErrorAlert error={normalizeNetworkError()} title="The rooms could not be loaded." onRetry={retries[0]} />
        <ErrorAlert error={normalizeNetworkError()} onRetry={retries[1]} />
        <Message variant="danger" title="Can't reach the motif server." body="What you see may be out of date." />
      </Shell>,
    );
    expect(failures()).toHaveLength(1);
    expect(failures()[0]).toHaveTextContent("Can't reach the motif server.What you see may be out of date.");
    await user.click(row().getByRole('button', { name: 'Retry' }));
    retries.forEach((retry) => expect(retry).toHaveBeenCalledTimes(1));
    await user.click(row().getByRole('button', { name: 'Dismiss notification' }));
    expect(failures()).toHaveLength(0);
  });

  // Verifies: FR-APP-006, NFR-APP-001
  it('says in place what is missing, with Retry, and tells the reason in the row', async () => {
    const user = userEvent.setup();
    const onRetry = vi.fn();
    const error = normalizeHttpError({ status: 500, body: { error: { code: 'internal_error', message: 'x' } } });
    render(
      <Shell>
        <ErrorAlert error={error} missing="The rooms could not be loaded." onRetry={onRetry} fills />
      </Shell>,
    );
    expect(row().getByText('Code: internal_error')).toBeInTheDocument();
    expect(row().queryByRole('button', { name: 'Retry' })).toBeNull();
    // Closing the message leaves the way back.
    await user.click(row().getByRole('button', { name: 'Dismiss notification' }));
    expect(main().getByText('The rooms could not be loaded.')).toBeInTheDocument();
    await user.click(main().getByRole('button', { name: 'Retry' }));
    expect(onRetry).toHaveBeenCalledTimes(1);
  });

  // Verifies: FR-APP-006, NFR-APP-002
  it('stays in a dialog, which covers the row', () => {
    render(
      <Shell>
        <DialogSurface isOpen aria-label="Rename">
          <Message variant="danger" title="Not saved." />
        </DialogSurface>
      </Shell>,
    );
    expect(within(screen.getByRole('dialog', { name: 'Rename' })).getByRole('alert')).toHaveTextContent('Not saved.');
    expect(document.querySelector('[data-message]')).toBeNull();
  });

  // Verifies: NFR-APP-002
  it('hands the focus to the page when the message goes with the focus in it', async () => {
    const user = userEvent.setup();
    function Failing() {
      const [failed, setFailed] = useState(true);
      return failed ? (
        <Message variant="danger" title="Not loaded." action={{ label: 'Retry', onPress: () => setFailed(false) }} />
      ) : null;
    }
    render(<Shell><Failing /></Shell>);
    await user.click(row().getByRole('button', { name: 'Retry' }));
    expect(failures()).toHaveLength(0);
    await waitFor(() => expect(screen.getByRole('heading', { name: 'Page' })).toHaveFocus());
  });

  // Verifies: FR-APP-006
  it('joins a failure told as a toast to a message with the same words, and no plain result to another', () => {
    function Telling() {
      const { addToast } = useToast();
      useEffect(() => {
        addToast({ variant: 'danger', title: 'Not saved.' });
        addToast({ variant: 'success', title: 'Added.' });
        addToast({ variant: 'success', title: 'Added.' });
      }, [addToast]);
      return <Message variant="danger" title="Not saved." />;
    }
    render(<Shell><Telling /></Shell>);
    expect(row().getAllByText('Not saved.')).toHaveLength(1);
    expect(row().getAllByText('Added.')).toHaveLength(2);
  });
});
