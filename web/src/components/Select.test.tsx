import { cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { Select } from './index';

describe('Select', () => {
  afterEach(() => {
    cleanup();
  });

  // Verifies: NFR-APP-002 (a disabled option stays listed, is announced as disabled and cannot be chosen)
  it('lists a disabled option and does not choose it', async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    render(
      <Select
        label="Room"
        value="a"
        onChange={onChange}
        options={[
          { id: 'a', label: 'Hall' },
          { id: 'b', label: 'Kitchen', isDisabled: true },
        ]}
      />,
    );
    await user.click(screen.getByRole('button', { name: /Room/ }));
    const kitchen = await screen.findByRole('option', { name: 'Kitchen' });
    expect(kitchen).toHaveAttribute('aria-disabled', 'true');
    await user.click(kitchen);
    expect(onChange).not.toHaveBeenCalled();
  });
});
