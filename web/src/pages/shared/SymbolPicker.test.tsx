import { act, cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { localeWrapper } from '../../test/testingLibrary';
import type { EntitySymbol, SymbolKind } from '../../api';
import { SymbolPicker } from './SymbolPicker';

function Harness({ kind = 'room', name: initialName = 'Garden', onChange, error }: { kind?: SymbolKind; name?: string; onChange?: (value: EntitySymbol | null) => void; error?: string }) {
  const [name, setName] = useState(initialName);
  const [value, setValue] = useState<EntitySymbol | null>(null);
  return (
    <>
      <input aria-label="Name" value={name} onChange={(event) => setName(event.target.value)} />
      <SymbolPicker
        kind={kind}
        name={name}
        value={value}
        error={error}
        onChange={(next) => {
          onChange?.(next);
          setValue(next);
        }}
      />
    </>
  );
}

const suggested = () => document.querySelector('[data-suggested]')?.querySelector('input')?.value;

afterEach(() => {
  cleanup();
});

describe('SymbolPicker (ADR 0118)', () => {
  // Verifies: FR-ROOM-002, DR-ROOM-001, NFR-APP-002 (a labelled radio group of 24 symbols that previews the name's suggestion live)
  it('offers the 24 symbols by name and follows the typed name with its suggestion', async () => {
    const user = userEvent.setup();
    render(<Harness />);
    const group = screen.getByRole('radiogroup', { name: 'Symbol' });
    expect(screen.getAllByRole('radio')).toHaveLength(24);
    expect(screen.getByRole('radio', { name: 'Cooking pot' })).not.toBeChecked();
    expect(suggested()).toBe('plant');
    expect(group).toHaveAccessibleDescription('Suggested from the name: Plant.');
    expect(screen.queryByRole('button', { name: 'Use the suggestion' })).toBeNull();

    await user.clear(screen.getByRole('textbox', { name: 'Name' }));
    await user.type(screen.getByRole('textbox', { name: 'Name' }), 'Keller');
    expect(suggested()).toBe('stairs_down');
    await user.clear(screen.getByRole('textbox', { name: 'Name' }));
    await user.type(screen.getByRole('textbox', { name: 'Name' }), 'Atelier');
    expect(suggested()).toBeUndefined();
    expect(group).toHaveAccessibleDescription('The name suggests no symbol, so the house icon is shown.');
  });

  // Verifies: FR-ROOM-002, NFR-APP-002 (choose by keyboard, then go back to the suggestion with focus kept in the grid)
  it('chooses a symbol with the arrow keys and goes back to the suggestion', async () => {
    const user = userEvent.setup();
    const onChange = vi.fn<(value: EntitySymbol | null) => void>();
    render(<Harness onChange={onChange} />);
    await user.click(screen.getByRole('radio', { name: 'Sun' }));
    expect(onChange).toHaveBeenLastCalledWith('sun');
    expect(screen.getByRole('radio', { name: 'Sun' })).toBeChecked();
    expect(suggested()).toBeUndefined();
    await user.keyboard('{ArrowRight}');
    expect(onChange).toHaveBeenLastCalledWith('stairs_down');
    expect(screen.getByRole('radiogroup')).toHaveAccessibleDescription('Chosen: Stairs down.');

    await user.click(screen.getByRole('button', { name: 'Use the suggestion' }));
    expect(onChange).toHaveBeenLastCalledWith(null);
    expect(screen.queryByRole('radio', { checked: true })).toBeNull();
    expect(suggested()).toBe('plant');
    await act(() => new Promise((resolve) => requestAnimationFrame(resolve)));
    expect(document.activeElement).toBe(screen.getByRole('radio', { name: 'Plant' }));
  });

  // Verifies: FR-GRP-002, NFR-APP-002 (German names; a group without a suggestion shows the layers; a refused symbol is marked)
  it('names the symbols in German and says the layers stand for a group without a suggestion', () => {
    const refused = 'Dieses Symbol ist nicht verfügbar. Wähle ein anderes.';
    render(<Harness kind="speakerGroup" name="Abend" error={refused} />, { wrapper: localeWrapper('de') });
    expect(screen.getByRole('radio', { name: 'Kochtopf' })).toBeInTheDocument();
    const group = screen.getByRole('radiogroup', { name: 'Symbol' });
    expect(group).toHaveAccessibleDescription(expect.stringContaining('Ebenen') as unknown as string);
    expect(group).toHaveAccessibleDescription(expect.stringContaining(refused) as unknown as string);
    expect(screen.getByRole('alert')).toHaveTextContent(refused);
  });
});
