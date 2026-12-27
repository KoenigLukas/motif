import { cleanup, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { localeWrapper } from '../test/testingLibrary';
import { PreStartSummary } from './PreStartSummary';
import { StopResultPanel } from './StopResultPanel';
import { TransportControls } from './TransportControls';

describe('Playback, library and rights components in German', () => {
  afterEach(cleanup);

  // Verifies: NFR-APP-001 (German built-in texts of TransportControls)
  it('TransportControls shows German labels and names', () => {
    render(
      <TransportControls
        mode="playing"
        targetName="Terrasse"
        isLastItem
        onPause={() => {}}
        onResume={() => {}}
        onNext={() => {}}
        onPrevious={() => {}}
        onRepeat={() => {}}
      />,
      { wrapper: localeWrapper('de') },
    );
    expect(screen.getByRole('button', { name: 'Wiedergabe auf Terrasse pausieren' })).toBeTruthy();
    expect(
      screen.getByRole('button', { name: 'Wiedergabe auf Terrasse beenden: Es gibt keinen nächsten Song' }),
    ).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Vorheriger Song auf Terrasse' })).toBeTruthy();
    expect(
      screen.getByRole('button', { name: 'Wiederholen ist auf Terrasse aus. Zu „Alle wiederholen“ wechseln' }),
    ).toBeTruthy();
    expect(screen.getByRole('group', { name: 'Wiedergabesteuerung für Terrasse' })).toBeTruthy();
  });

  // Verifies: NFR-APP-001 (German built-in texts of StopResultPanel and PreStartSummary)
  it('StopResultPanel and PreStartSummary use German sentences', () => {
    render(
      <>
        <StopResultPanel
          targetName="Terrasse"
          members={[
            { name: 'Grill', result: 'refused' },
            { name: 'Loft', result: 'refused' },
          ]}
        />
        <PreStartSummary willPlay={['Grill', 'Loft']} />
      </>,
      { wrapper: localeWrapper('de') },
    );
    expect(screen.getByText('Stoppen fehlgeschlagen')).toBeTruthy();
    expect(screen.getByText(/Grill und Loft haben das Stoppen abgelehnt/)).toBeTruthy();
    expect(screen.getByText('Spielt auf 2 Lautsprechern: Grill, Loft.')).toBeTruthy();
  });
});
