import { useState } from 'react';
import { cleanup, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { PairingComparison, PreStartSummary, SourceToggle, StopResultPanel, VolumeSlider } from './index';

afterEach(() => {
  cleanup();
});

describe('SourceToggle', () => {
  // Verifies: NFR-APP-002 (labelled radio group, Bluetooth preselected, keyboard)
  it('is a labelled group with Bluetooth selected and no Files option by default', () => {
    render(<SourceToggle value="bluetooth" onChange={() => undefined} />);
    const group = screen.getByRole('radiogroup', { name: 'Source' });
    const bluetooth = within(group).getByRole('radio', { name: /Bluetooth/ });
    expect(bluetooth).toBeChecked();
    expect(bluetooth).toHaveAccessibleDescription('Play what your phone plays. You connect the phone after starting.');
    expect(screen.queryByRole('radio', { name: /Files/ })).not.toBeInTheDocument();
  });

  // Verifies: NFR-APP-002 (a disabled option stays visible with its reason and cannot be chosen)
  it('draws Files as a disabled option with its reason and Retry, and does not choose it', async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    const onRetry = vi.fn();
    render(
      <SourceToggle
        value="bluetooth"
        onChange={onChange}
        files={{ description: 'Libraries could not be loaded.', isDisabled: true, onRetry }}
      />,
    );
    const files = screen.getByRole('radio', { name: /Files from a library/ });
    expect(files).toBeDisabled();
    expect(files).toHaveAccessibleDescription('Libraries could not be loaded.');
    await user.click(files);
    expect(onChange).not.toHaveBeenCalled();
    await user.click(screen.getByRole('button', { name: 'Retry' }));
    expect(onRetry).toHaveBeenCalledTimes(1);
  });

  // Verifies: NFR-APP-002 (BL-1: Files is a source the user can choose, described)
  it('offers Files with its description and reports the choice', async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    render(<SourceToggle value="bluetooth" onChange={onChange} files={{ description: 'Play audio files.' }} />);
    const files = screen.getByRole('radio', { name: /Files from a library/ });
    expect(files).toHaveAccessibleDescription('Play audio files.');
    expect(screen.queryByRole('button', { name: 'Retry' })).not.toBeInTheDocument();
    await user.click(files);
    expect(onChange).toHaveBeenCalledWith('files');
  });
});

describe('PreStartSummary', () => {
  // Verifies: FR-PLAY-007 (members that will play, skipped with reason, busy elsewhere)
  it('lists playing, skipped and busy members with the design text', () => {
    render(
      <PreStartSummary
        willPlay={['Deck', 'Grill']}
        skipped={['Porch']}
        busy={['Grill']}
      />,
    );
    const section = screen.getByRole('region', { name: 'What will play' });
    expect(within(section).getByText('Plays on 2 speakers: Deck, Grill.')).toBeInTheDocument();
    expect(
      within(section).getByText("Offline, will be skipped: Porch. It won't join later."),
    ).toBeInTheDocument();
    expect(
      within(section).getByText(
        'Already playing elsewhere: Grill. Starting will be refused until that playback stops.',
      ),
    ).toBeInTheDocument();
    expect(
      within(section).getByText('After you start, motif waits for your phone to connect.'),
    ).toBeInTheDocument();
    expect(within(section).getAllByRole('listitem')).toHaveLength(4);
  });

  it('reads a single speaker as one line and uses the plural for several skipped members', () => {
    const { rerender } = render(<PreStartSummary willPlay={['Deck']} isSingleSpeaker />);
    expect(screen.getByText('Deck. Online.')).toBeInTheDocument();
    rerender(<PreStartSummary willPlay={[]} skipped={['Deck', 'Grill']} />);
    expect(
      screen.getByText("Offline, will be skipped: Deck, Grill. They won't join later."),
    ).toBeInTheDocument();
    rerender(<PreStartSummary willPlay={[]} skipped={['Deck']} isSingleSpeaker />);
    expect(screen.getByText('Deck. Offline.')).toBeInTheDocument();
  });
});

function VolumeHarness({
  onChangeEnd,
  isSaving,
}: {
  onChangeEnd?: (v: number) => void;
  isSaving?: boolean;
}) {
  const [value, setValue] = useState(40);
  return (
    <VolumeSlider
      label="This speaker's level"
      srLabelSuffix="for Grill"
      value={value}
      onChange={setValue}
      onChangeEnd={onChangeEnd}
      isSaving={isSaving}
    />
  );
}

describe('VolumeSlider', () => {

  // Verifies: NFR-APP-002 (Keyboard only: arrows step 1, PageUp and PageDown step 10, Home and End)
  it('steps with the keyboard and commits each step', async () => {
    const user = userEvent.setup();
    const onChangeEnd = vi.fn();
    render(<VolumeHarness onChangeEnd={onChangeEnd} />);
    const slider = screen.getByRole('slider');
    slider.focus();
    await user.keyboard('{ArrowRight}');
    expect(screen.getByText('41%')).toBeInTheDocument();
    await user.keyboard('{PageUp}');
    expect(screen.getByText('51%')).toBeInTheDocument();
    await user.keyboard('{PageDown}{PageDown}');
    expect(screen.getByText('31%')).toBeInTheDocument();
    await user.keyboard('{Home}');
    expect(screen.getByText('Muted')).toBeInTheDocument();
    await user.keyboard('{End}');
    expect(screen.getByText('100%')).toBeInTheDocument();
    expect(onChangeEnd).toHaveBeenCalled();
  });

  // Verifies: NFR-APP-002 (a soft-disabled slider stays focusable and says why)
  it('soft-disables with a reason: focusable, aria-disabled, described, and ignores keys', async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    const onChangeEnd = vi.fn();
    render(
      <VolumeSlider
        label="Master"
        value={50}
        isDisabled
        disabledReason="Grill is reconnecting."
        onChange={onChange}
        onChangeEnd={onChangeEnd}
      />,
    );
    const slider = screen.getByRole('slider');
    expect(slider).not.toBeDisabled();
    expect(slider).toHaveAttribute('aria-disabled', 'true');
    expect(slider).toHaveAccessibleDescription('Grill is reconnecting.');
    expect(screen.getByText('Grill is reconnecting.')).toBeInTheDocument();
    await user.tab();
    expect(slider).toHaveFocus();
    await user.keyboard('{ArrowRight}{PageUp}{End}');
    expect(slider).toHaveAttribute('aria-valuetext', '50%');
    expect(onChange).not.toHaveBeenCalled();
    expect(onChangeEnd).not.toHaveBeenCalled();
  });
});

describe('PairingComparison', () => {
  // Verifies: FR-AUDIO-002 (code in two groups, read digit by digit; match and no match actions)
  it('shows the code and both actions, and reports the answer', async () => {
    const user = userEvent.setup();
    const onAnswer = vi.fn();
    render(<PairingComparison code="482913" state="shown" validFor="0:42" onAnswer={onAnswer} />);
    const region = screen.getByRole('region', { name: 'Pair your phone' });
    expect(within(region).getByText('Does your phone show this number?')).toBeInTheDocument();
    expect(within(region).getByText('482 913')).toBeInTheDocument();
    expect(within(region).getByText('4 8 2 9 1 3')).toBeInTheDocument();
    expect(within(region).getByText('Valid for 0:42.')).toBeInTheDocument();
    expect(within(region).getByText('Confirm on your phone too.')).toBeInTheDocument();
    expect(screen.getByRole('status')).toHaveTextContent('Your phone wants to pair. Compare the number.');
    await user.click(screen.getByRole('button', { name: 'Yes, it matches' }));
    await user.click(screen.getByRole('button', { name: "No, it doesn't match" }));
    expect(onAnswer).toHaveBeenNthCalledWith(1, true);
    expect(onAnswer).toHaveBeenNthCalledWith(2, false);
  });

  it('shows Confirming... on the pressed button and disables the other while answering', () => {
    render(
      <PairingComparison code="482913" state="answering" pendingAnswer="accept" onAnswer={vi.fn()} />,
    );
    expect(screen.getByRole('button', { name: /Confirming/ })).toHaveAttribute('aria-disabled', 'true');
    expect(screen.getByRole('button', { name: "No, it doesn't match" })).toBeDisabled();
  });

  // Verifies: FR-AUDIO-002 (D-194)
  it('shows the accepted, failed and invalid texts without buttons; accepted keeps the code', () => {
    const { rerender } = render(<PairingComparison code="482913" state="accepted" onAnswer={vi.fn()} />);
    expect(screen.getByText('Confirm on your phone too.')).toBeInTheDocument();
    expect(screen.getByText('482 913')).toBeInTheDocument();
    expect(screen.queryByRole('button')).not.toBeInTheDocument();
    rerender(<PairingComparison code="482913" state="failed" onAnswer={vi.fn()} />);
    expect(
      screen.getByText("Pairing didn't work. Tap the speaker in your phone's Bluetooth settings to try again."),
    ).toBeInTheDocument();
    expect(screen.queryByRole('button')).not.toBeInTheDocument();
    rerender(<PairingComparison code="482913" state="invalid" onAnswer={vi.fn()} />);
    expect(
      screen.getByText("That number is no longer valid. Tap the speaker in your phone's Bluetooth settings again."),
    ).toBeInTheDocument();
    expect(screen.queryByRole('button')).not.toBeInTheDocument();
  });

  it('removes the buttons when expired and says so', () => {
    render(<PairingComparison code="482913" state="expired" onAnswer={vi.fn()} />);
    expect(screen.queryByRole('button')).not.toBeInTheDocument();
    expect(
      screen.getByText('This number has expired. If your phone tries again, a new number appears here.'),
    ).toBeInTheDocument();
    expect(screen.getByText('4 8 2 9 1 3, expired')).toBeInTheDocument();
  });

  it('keeps the card and answers after a stale-answer warning', () => {
    render(
      <PairingComparison
        code="482913"
        state="shown"
        staleNotice="The playback changed while you were answering. Check the number again."
        onAnswer={vi.fn()}
      />,
    );
    expect(screen.getByText(/The playback changed/)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Yes, it matches' })).toBeInTheDocument();
  });
});

describe('StopResultPanel', () => {

  // Verifies: FR-PLAY-007 (Backend idle is not confirmed silence)
  it('lists unconfirmed speakers as not confirmed, never as silent', () => {
    render(
      <StopResultPanel
        targetName="Patio"
        members={[
          { name: 'Deck', result: 'confirmed' },
          { name: 'Grill', result: 'unconfirmed' },
        ]}
      />,
    );
    const panel = screen.getByRole('status');
    expect(
      within(panel).getByText(
        "Grill didn't confirm that it stopped. It should go quiet by itself within about 35 seconds, but motif can't confirm that.",
      ),
    ).toBeInTheDocument();
    expect(within(panel).getByText('Grill: stop not confirmed.')).toBeInTheDocument();
    expect(within(panel).getByText('Deck stopped.')).toBeInTheDocument();
    expect(within(panel).queryByRole('button')).not.toBeInTheDocument();
  });

  // Verifies: FR-PLAY-002 (Explicit refusal is terminal)
  it('is an alert with Try stop again when a speaker refused', async () => {
    const user = userEvent.setup();
    const onRetry = vi.fn();
    render(
      <StopResultPanel
        targetName="Patio"
        members={[
          { name: 'Deck', result: 'confirmed' },
          { name: 'Grill', result: 'refused' },
        ]}
        onRetry={onRetry}
      />,
    );
    const panel = screen.getByRole('alert');
    expect(
      within(panel).getByText(
        'Stop failed: Grill refused to stop. The session is kept so nothing starts playing again by itself. Try again.',
      ),
    ).toBeInTheDocument();
    await user.click(within(panel).getByRole('button', { name: 'Try stop again' }));
    expect(onRetry).toHaveBeenCalledOnce();
  });
});
