import { cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { SortSelect } from './index';

describe('SortSelect', () => {
  afterEach(() => {
    cleanup();
  });

  // Verifies: FR-AUDIO-020
  // D-228: the name sort orders by file name and says so.
  it('is named "Sort by", shows the value and lists My order, Name and Newest', async () => {
    const user = userEvent.setup();
    render(<SortSelect value="name" onChange={() => undefined} />);
    const button = screen.getByRole('button', { name: /Sort by/ });
    expect(button.textContent).toContain('Name');
    await user.click(button);
    const options = await screen.findAllByRole('option');
    expect(options.map((o) => o.textContent)).toEqual(['My order', 'Name', 'Newest']);
  });

  // Verifies: FR-AUDIO-020
  it('reports the chosen sort and by keyboard', async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    render(<SortSelect value="default" onChange={onChange} />);
    await user.click(screen.getByRole('button', { name: /Sort by/ }));
    await user.click(await screen.findByRole('option', { name: 'Newest' }));
    expect(onChange).toHaveBeenLastCalledWith('newest');
    screen.getByRole('button', { name: /Sort by/ }).focus();
    await user.keyboard('{Enter}');
    await user.keyboard('{ArrowDown}{Enter}');
    expect(onChange).toHaveBeenLastCalledWith('name');
  });

  // Verifies: FR-AUDIO-020
  it('is disabled while a read runs', () => {
    render(<SortSelect value="default" onChange={() => undefined} isDisabled />);
    expect(screen.getByRole('button', { name: /Sort by/ })).toBeDisabled();
  });
});
