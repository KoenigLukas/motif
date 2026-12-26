import { cleanup, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it } from 'vitest';
import { LANGUAGE_STORAGE_KEY, LocaleProvider } from '../../i18n';
import { localeWrapper } from '../../test/testingLibrary';
import { APPEARANCE_KEYS } from '../../theme/appearance';
import { COLOR_SCHEME_KEY } from '../../theme/colorScheme';
import { AppearanceCard } from './AppearanceCard';

afterEach(() => {
  cleanup();
  window.localStorage.clear();
  document.documentElement.removeAttribute('data-transparency');
  document.documentElement.removeAttribute('data-motion');
  document.documentElement.removeAttribute('data-theme');
  document.documentElement.removeAttribute('lang');
});

// Verifies: NFR-APP-002
describe('AppearanceCard', () => {
  // Verifies: NFR-APP-002 (the switch role carries the state, no On/Off word)
  it('toggles each switch, sets the html attribute and stores the choice', async () => {
    const user = userEvent.setup();
    render(<AppearanceCard />);
    expect(screen.getByRole('heading', { name: 'Look' })).toBeInTheDocument();
    const transparency = screen.getByRole('switch', { name: 'Less transparency' });
    const motion = screen.getByRole('switch', { name: 'Less motion' });
    expect(transparency).not.toBeChecked();
    expect(screen.getAllByRole('switch', { checked: false })).toHaveLength(2);

    await user.click(transparency);
    expect(transparency).toBeChecked();
    expect(document.documentElement.getAttribute('data-transparency')).toBe('reduce');
    expect(window.localStorage.getItem(APPEARANCE_KEYS.transparency)).toBe('1');

    motion.focus();
    await user.keyboard(' ');
    expect(document.documentElement.getAttribute('data-motion')).toBe('reduce');
    expect(screen.getAllByRole('switch', { checked: true })).toHaveLength(2);

    await user.click(transparency);
    expect(document.documentElement.hasAttribute('data-transparency')).toBe(false);
    expect(window.localStorage.getItem(APPEARANCE_KEYS.transparency)).toBeNull();
  });

  // Verifies: NFR-APP-002 (FEAT-163: System, Light or Dark; a choice equal to the system's is kept)
  it('sets System, Light or Dark on the page and in storage', async () => {
    const user = userEvent.setup();
    render(<AppearanceCard />);
    expect(screen.getByRole('radio', { name: 'System' })).toBeChecked();

    await user.click(screen.getByRole('radio', { name: 'Light' }));
    expect(document.documentElement.getAttribute('data-theme')).toBe('light');
    expect(window.localStorage.getItem(COLOR_SCHEME_KEY)).toBe('light');
    expect(screen.getByRole('radio', { name: 'Light' })).toBeChecked();

    await user.click(screen.getByRole('radio', { name: 'Dark' }));
    expect(document.documentElement.getAttribute('data-theme')).toBe('dark');
    expect(window.localStorage.getItem(COLOR_SCHEME_KEY)).toBe('dark');

    await user.click(screen.getByRole('radio', { name: 'System' }));
    expect(document.documentElement.hasAttribute('data-theme')).toBe(false);
    expect(window.localStorage.getItem(COLOR_SCHEME_KEY)).toBeNull();
  });

  // Verifies: NFR-APP-001 (D-165)
  it('switches the language to Deutsch at once, sets <html lang> and stores the choice', async () => {
    const user = userEvent.setup();
    render(<AppearanceCard />, { wrapper: localeWrapper('en') });
    const english = screen.getByRole('radio', { name: 'English' });
    expect(english).toBeChecked();
    expect(screen.getByText('Deutsch')).toHaveAttribute('lang', 'de');
    expect(document.documentElement.lang).toBe('en');

    await user.click(screen.getByRole('radio', { name: 'Deutsch' }));
    expect(screen.getByRole('heading', { name: 'Darstellung' })).toBeInTheDocument();
    expect(screen.getByRole('switch', { name: 'Weniger Bewegung' })).toBeInTheDocument();
    expect(screen.getByRole('radio', { name: 'Dunkel' })).toBeInTheDocument();
    expect(screen.getByRole('radio', { name: 'Deutsch' })).toBeChecked();
    expect(document.documentElement.lang).toBe('de');
    expect(window.localStorage.getItem(LANGUAGE_STORAGE_KEY)).toBe('de');
  });

  // Verifies: NFR-APP-001 (D-165)
  it('keeps the stored language after a reload', () => {
    window.localStorage.setItem(LANGUAGE_STORAGE_KEY, 'de');
    render(<AppearanceCard />, {
      wrapper: ({ children }) => <LocaleProvider>{children}</LocaleProvider>,
    });
    expect(screen.getByRole('heading', { name: 'Darstellung' })).toBeInTheDocument();
    expect(screen.getByRole('radio', { name: 'Deutsch' })).toBeChecked();
  });
});
