import type { IntlShape } from 'react-intl';
import { memoByIntl } from './textMemo';

/** The alert of a session-volume control (change-volume CV). */
export interface SessionVolumeProblem {
  readonly variant: 'danger' | 'warning';
  readonly title: string;
}

/**
 * The words of the session volume controls (CD5 change-volume, playback-sessions PB-10, PB-13, PB-20).
 * The four numbers keep apart: "Master", "Session volume of {speaker}", the volume line "Volume N" and the saved
 * volume, each always shown as the server returned it (FR-AUDIO-010: never computed here).
 */
export const volumeText = memoByIntl((intl: IntlShape) => ({
  MASTER_LABEL: intl.formatMessage({ id: 'playback.volume.master' }),
  SPEAKER_SECTION_HEADING: intl.formatMessage({ id: 'playback.volume.speakerSection' }),
  /** E1 override of 5.3 (adds the range). */
  VOLUME_RANGE_TEXT: intl.formatMessage({ id: 'playback.volume.rangeText' }),
  /** E1: master asked for a single-speaker session (`/volume no_master_volume`). */
  NO_MASTER_TEXT: intl.formatMessage({ id: 'playback.volume.noMasterText' }),
  /** E2: the silent retry also found the playback changed (5.3). */
  STALE_TEXT: intl.formatMessage({ id: 'playback.volume.staleText' }),
  /** E3 (5.3). */
  ENDED_TEXT: intl.formatMessage({ id: 'playback.volume.endedText' }),
  /** E7 (5.3). */
  FORBIDDEN_TEXT: intl.formatMessage({ id: 'playback.volume.forbiddenText' }),
  /** PB-20: a busy speaker shows no session details. */
  IN_USE_ELSEWHERE_TEXT: intl.formatMessage({ id: 'playback.volume.inUseElsewhere' }),
}));

/** The per-speaker session volume label (restyle map, Slider row): "Session volume of Deck". */
export function levelLabel(intl: IntlShape, speakerName: string): string {
  return intl.formatMessage({ id: 'playback.volume.level' }, { speaker: speakerName });
}

/**
 * "Volume 40", "Volume 40, not confirmed": the resulting output as returned. A Master below 100 is
 * named after it ("Volume 40 (Master at 50)"), so the output is not read as the speaker's own level
 * (FR-AUDIO-010).
 */
export function outputLine(
  intl: IntlShape,
  output: number,
  options: { readonly unconfirmed?: boolean; readonly master?: number | null } = {},
): string {
  const master = options.master;
  if (master !== null && master !== undefined && master < 100) {
    return intl.formatMessage(
      { id: options.unconfirmed ? 'playback.volume.outputUnconfirmedWithMaster' : 'playback.volume.outputWithMaster' },
      { output, master },
    );
  }
  return intl.formatMessage(
    { id: options.unconfirmed ? 'playback.volume.outputUnconfirmed' : 'playback.volume.output' },
    { output },
  );
}

/** E5 (node_refused, node_timeout): names the speaker and says what may still be true. */
export function volumeNotConfirmedText(intl: IntlShape, names: readonly string[]): string {
  if (names.length === 0) {
    return intl.formatMessage({ id: 'playback.volume.notConfirmedUnnamed' });
  }
  return intl.formatMessage(
    { id: 'playback.volume.notConfirmed' },
    { names: intl.formatList(names, { type: 'conjunction' }), count: names.length },
  );
}

/** E4 and CV-1: an offline speaker's level cannot be changed. */
export function offlineLevelText(intl: IntlShape, name: string): string {
  return intl.formatMessage({ id: 'playback.volume.offlineLevel' }, { name });
}

/** CV-5: a member was offline during a master change. */
export function offlineAfterMasterText(intl: IntlShape, name: string): string {
  return intl.formatMessage({ id: 'playback.volume.offlineAfterMaster' }, { name });
}

/** PB-20: the saved volume is not changed by the session level. */
export function appliesOnlyText(intl: IntlShape, savedVolume: number): string {
  return intl.formatMessage({ id: 'playback.volume.appliesOnly' }, { savedVolume });
}

/**
 * CV-1: why a member's level slider is disabled, or null when it can be used. PROVISIONAL for
 * `recovering` and `output_fault` (ADR 0004): a hint only, the server decides.
 */
export function memberDisabledReason(intl: IntlShape, status: string, name: string): string | null {
  switch (status) {
    case 'offline':
      return offlineLevelText(intl, name);
    // BUG-096: the server refuses the level of a speaker it has not prepared yet.
    case 'starting':
      return intl.formatMessage({ id: 'playback.volume.joining' }, { name });
    case 'recovering':
      return intl.formatMessage({ id: 'playback.volume.reconnecting' }, { name });
    case 'output_fault':
      return intl.formatMessage({ id: 'playback.volume.outputFault' }, { name });
    default:
      return null;
  }
}

/** CV-1: `stopping` and `stop_unconfirmed` members show no slider. */
export function memberHasSlider(status: string): boolean {
  return status !== 'stopping' && status !== 'stop_unconfirmed';
}

/** E11 (README C5 override of 5.3): `rate_limited` with the wait from `details.retryAfterSeconds`. */
export function rateLimitedText(intl: IntlShape, seconds: number): string {
  return intl.formatMessage({ id: 'playback.volume.rateLimited' }, { seconds });
}
