import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { normalizeHttpError } from '../errors/catalogue';
import type { UploadItem, UploadItemState } from '../api/uploadQueue';
import { UploadDropZone } from './UploadDropZone';
import { UploadList } from './UploadList';

function item(id: string, name: string, state: UploadItemState, size = 1_500_000): UploadItem {
  return { id, name, size, target: { libraryId: 'lib', folderId: 'f', folderName: 'Live' }, state };
}

function apiFailure(status: number, code: string, details?: Record<string, unknown>): UploadItemState {
  return {
    kind: 'failed',
    failure: { kind: 'api', error: normalizeHttpError({ status, body: { error: { code, message: code, details } } }) },
  };
}

const noop = () => undefined;

describe('UploadList', () => {
  afterEach(cleanup);

  // Verifies: FR-AUDIO-018, NFR-APP-002
  it('shows the states, a named progress bar and a polite count', () => {
    render(
      <UploadList
        items={[
          item('1', 'Moon.flac', { kind: 'uploading', percent: 40 }),
          item('2', 'Blue.flac', { kind: 'waiting' }),
          item('3', 'Sketch.mp3', { kind: 'done', result: { itemId: 'x', name: 'Sketch.mp3', role: 'audio' } }),
          item('4', 'Demo.wav', { kind: 'cancelled' }),
        ]}
        onCancel={noop}
        onRetry={noop}
        onClearFinished={noop}
      />,
    );
    expect(screen.getByRole('status')).toHaveTextContent('1 of 4 uploaded.');
    const bar = screen.getByRole('progressbar', { name: 'Uploading Moon.flac' });
    expect(bar).toHaveAttribute('value', '40');
    expect(screen.getByText('Uploading 40%')).toBeInTheDocument();
    expect(screen.getByText('Waiting, to Live')).toBeInTheDocument();
    expect(screen.getByText('Uploaded')).toBeInTheDocument();
    expect(screen.getByText('Cancelled.')).toBeInTheDocument();
    expect(screen.getAllByText('1.4 MB')).toHaveLength(4);
  });

  // Verifies: FR-AUDIO-018 (E9)
  it('shows the E9 text on a row cancelled because Manage was lost, and the drop limit text', () => {
    render(
      <UploadList
        items={[
          item('1', 'Moon.flac', { kind: 'cancelled', reason: 'rightsLost' }),
          item('2', 'Big', { kind: 'failed', failure: { kind: 'tooMany', limit: 500 } }),
        ]}
        onCancel={noop}
        onRetry={noop}
        onClearFinished={noop}
      />,
    );
    expect(screen.getByText("You can't change this library. Ask an administrator for access.")).toBeInTheDocument();
    expect(screen.getByText(/At most 500 files/)).toBeInTheDocument();
    expect(screen.queryByText('Cancelled.')).not.toBeInTheDocument();
  });

  // Verifies: FR-AUDIO-018, NFR-APP-002
  it('cancels by keyboard and keeps focus on the row', async () => {
    const user = userEvent.setup({ delay: null });
    const onCancel = vi.fn();
    render(<UploadList items={[item('1', 'Moon.flac', { kind: 'uploading', percent: 5 })]} onCancel={onCancel} onRetry={noop} onClearFinished={noop} />);
    await user.tab();
    const cancel = screen.getByRole('button', { name: 'Cancel upload of Moon.flac' });
    expect(cancel).toHaveFocus();
    await user.keyboard('{Enter}');
    expect(onCancel).toHaveBeenCalledWith('1');
    expect(screen.getByRole('listitem')).toHaveFocus();
  });

  // Verifies: FR-AUDIO-018
  it.each([
    ['name_taken', 409, "A file called 'Moon.cue' already exists here. Rename it and upload again.", false],
    ['item_unsupported', 400, "Moon.cue isn't a supported file. Supported: MP3, FLAC, WAV, AAC in M4A, Ogg Vorbis or Opus, and JPEG or PNG for a cover.", false],
    ['body_too_large', 413, 'Moon.cue is too large to upload. The limit is set by the server administrator.', false],
    ['storage_full', 507, 'The server has no space left for this file. Ask an administrator to free space.', true],
    ['library_read_only', 409, "This library is read-only. motif can't add or remove files here.", false],
    ['forbidden', 403, "You can't change this library. Ask an administrator for access.", false],
    ['rate_limited', 429, 'Too many requests. Try again in a moment.', true],
    ['internal_error', 500, 'Connection lost. Moon.cue was not uploaded.', true],
  ])('words %s on its row (retry: %s)', (code, status, text, retry) => {
    render(<UploadList items={[item('1', 'Moon.cue', apiFailure(status, code))]} onCancel={noop} onRetry={noop} onClearFinished={noop} />);
    expect(screen.getByRole('alert')).toHaveTextContent(text);
    expect(screen.queryByRole('button', { name: 'Retry upload of Moon.cue' }) !== null).toBe(retry);
  });

  it('words a refused name on the field and a stopped file', () => {
    render(
      <UploadList
        items={[
          item('1', 'a.flac', apiFailure(400, 'validation_failed', { fields: [{ field: 'name', problem: 'bad' }] })),
          item('2', 'b.flac', { kind: 'stopped' }),
        ]}
        onCancel={noop}
        onRetry={noop}
        onClearFinished={noop}
      />,
    );
    expect(screen.getByRole('alert')).toHaveTextContent('Use a name without slashes');
    expect(screen.getByText('Stopped: no space left.')).toBeInTheDocument();
    expect(screen.getAllByRole('button', { name: /^Retry upload/ })).toHaveLength(1);
  });

  it('counts down the 429 pause and offers Cancel', () => {
    render(<UploadList items={[item('1', 'a.flac', { kind: 'rateWait', seconds: 8 })]} onCancel={noop} onRetry={noop} onClearFinished={noop} />);
    expect(screen.getByText('Too many requests. Waiting 8 seconds.')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Cancel upload of a.flac' })).toBeInTheDocument();
  });

  // Verifies: NFR-APP-002
  it('moves focus to the row after Retry and to the heading after Clear finished', async () => {
    const user = userEvent.setup({ delay: null });
    render(<UploadList items={[item('1', 'a.flac', apiFailure(507, 'storage_full'))]} onCancel={noop} onRetry={noop} onClearFinished={noop} />);
    await user.tab();
    expect(screen.getByRole('button', { name: 'Retry upload of a.flac' })).toHaveFocus();
    await user.keyboard('{Enter}');
    expect(screen.getByRole('listitem')).toHaveFocus();
    await user.click(screen.getByRole('button', { name: 'Clear finished' }));
    expect(screen.getByRole('heading', { name: 'Uploads' })).toHaveFocus();
  });

  // Verifies: FR-AUDIO-018
  it('words the two refused-name texts and the unavailable library', () => {
    render(
      <UploadList
        items={[
          item('1', 'a.flac', { kind: 'failed', failure: { kind: 'invalidName', reason: 'characters' } }),
          item('2', 'b.flac', { kind: 'failed', failure: { kind: 'invalidName', reason: 'tooLong' } }),
          item('3', 'c.flac', apiFailure(409, 'library_unavailable')),
        ]}
        onCancel={noop}
        onRetry={noop}
        onClearFinished={noop}
      />,
    );
    const alerts = screen.getAllByRole('alert').map((alert) => alert.textContent);
    expect(alerts).toEqual([
      'Use a name without slashes, and not starting with a dot.',
      'This name is too long. Use a shorter name.',
      "The server can't read this library. Check that it is mounted.",
    ]);
  });

  // Verifies: FR-AUDIO-018, NFR-APP-002
  it('announces progress in 25 % steps once per step and "<name> uploaded."', () => {
    const props = { onCancel: noop, onRetry: noop, onClearFinished: noop };
    const live = () => document.querySelector('[role="status"]');
    const list = (state: UploadItemState) => <UploadList items={[item('1', 'Moon.flac', state)]} {...props} />;
    const { rerender } = render(list({ kind: 'uploading', percent: 10 }));
    expect(live()).not.toHaveTextContent('Moon.flac:');
    rerender(list({ kind: 'uploading', percent: 26 }));
    expect(live()).toHaveTextContent('Moon.flac: 25%');
    rerender(list({ kind: 'uploading', percent: 30 }));
    expect(live()).toHaveTextContent('Moon.flac: 25%');
    rerender(list({ kind: 'uploading', percent: 51 }));
    expect(live()).toHaveTextContent('Moon.flac: 50%');
    expect(live()).not.toHaveTextContent('25%');
    rerender(list({ kind: 'done', result: { itemId: 'x', name: 'Moon.flac', role: 'audio' } }));
    expect(live()).toHaveTextContent('Moon.flac uploaded.');
    expect(document.querySelectorAll('[role="status"]')).toHaveLength(1);
  });
});

describe('UploadDropZone', () => {
  afterEach(cleanup);

  // Verifies: FR-AUDIO-018, NFR-APP-002
  it('opens the file picker from the keyboard and passes the chosen files', async () => {
    const user = userEvent.setup({ delay: null });
    const onFiles = vi.fn();
    render(<UploadDropZone onFiles={onFiles} folderName="Live" />);
    const input = screen.getByTestId('upload-file-input') as HTMLInputElement;
    expect(input).toHaveAttribute('multiple');
    const click = vi.spyOn(input, 'click');
    await user.tab();
    const button = screen.getByRole('button', { name: 'Upload files' });
    expect(button).toHaveFocus();
    await user.keyboard('{Enter}');
    expect(click).toHaveBeenCalled();
    const file = new File(['x'], 'Moon.flac');
    fireEvent.change(input, { target: { files: [file] } });
    expect(onFiles).toHaveBeenCalledWith([file], []);
    expect(screen.getByText('Drop files here to upload them to Live')).toBeInTheDocument();
    expect(screen.getByText('To set a cover, upload a JPEG or PNG named cover, folder or front.')).toBeInTheDocument();
  });

  // Verifies: FR-AUDIO-018
  it('walks a dropped folder and hands it to onFolders; without onFolders the folder keeps its row error', async () => {
    const file = new File(['x'], 'a.flac');
    const entry = {
      isFile: false,
      isDirectory: true,
      name: 'Album',
      createReader: () => {
        let done = false;
        return {
          readEntries: (ok: (entries: unknown[]) => void) => {
            ok(done ? [] : [{ isFile: true, isDirectory: false, name: 'a.flac', file: (cb: (f: File) => void) => cb(file) }]);
            done = true;
          },
        };
      },
    };
    const transfer = { types: ['Files'], files: [], items: [{ kind: 'file', webkitGetAsEntry: () => entry, getAsFile: () => null }] };
    const onFiles = vi.fn();
    const onFolders = vi.fn();
    const { unmount } = render(<UploadDropZone onFiles={onFiles} onFolders={onFolders} folderName="Live" />);
    fireEvent.drop(screen.getByTestId('upload-drop-zone'), { dataTransfer: transfer });
    await vi.waitFor(() => expect(onFolders).toHaveBeenCalled());
    expect(onFolders.mock.calls[0]![0]).toMatchObject({ tooMany: false, fileCount: 1, folders: [{ name: 'Album', files: [file] }] });
    expect(onFolders.mock.calls[0]![1]).toEqual(['Album']);
    expect(onFiles).not.toHaveBeenCalled();
    unmount();

    const plain = vi.fn();
    render(<UploadDropZone onFiles={plain} folderName="Live" />);
    fireEvent.drop(screen.getByTestId('upload-drop-zone'), { dataTransfer: transfer });
    expect(plain).toHaveBeenCalledWith([], ['Album']);
  });

  it('names dropped folders and does not pass them as files', () => {
    const onFiles = vi.fn();
    render(<UploadDropZone onFiles={onFiles} />);
    const dir = { kind: 'file', webkitGetAsEntry: () => ({ isDirectory: true, name: 'Album' }), getAsFile: () => null };
    fireEvent.drop(screen.getByTestId('upload-drop-zone'), { dataTransfer: { types: ['Files'], files: [], items: [dir] } });
    expect(onFiles).toHaveBeenCalledWith([], ['Album']);
  });
});
