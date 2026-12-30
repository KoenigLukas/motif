import { describe, expect, it } from 'vitest';
import { searchText } from './searchText';

describe('searchText', () => {
  // Verifies: FR-AUDIO-014 (songs that were copied from a Mac)
  it('finds a letter with dots or an accent however the file name spells it', () => {
    const fromMac = '03 Für Élise.mp3'.normalize('NFD');
    expect(fromMac).not.toContain('Für');
    for (const typed of ['für', 'FÜR', 'élise', 'für'.normalize('NFD')]) {
      expect(searchText(fromMac)).toContain(searchText(typed));
      expect(searchText('03 Für Élise.mp3')).toContain(searchText(typed));
    }
    expect(searchText(fromMac)).not.toContain(searchText('fur'));
  });
});
