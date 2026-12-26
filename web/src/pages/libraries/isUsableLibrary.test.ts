import { describe, expect, it } from 'vitest';
import { isUsableLibrary } from './useUsableLibraries';
import type { Library } from '../../api';

const base: Library = {
  id: '0193a5f2-7c1e-7000-8000-000000000603',
  name: 'Podcasts',
  published: false,
  availability: 'available',
  rights: { use: true, manage: false },
  canUpload: false,
};

describe('isUsableLibrary', () => {
  // Verifies: FR-PERM-004, FR-PERM-010 (a Use grant opens an unpublished library for playback)
  it('offers an unpublished library the caller has Use on through a grant', () => {
    expect(isUsableLibrary(base)).toBe(true);
  });

  it('keeps a published library and refuses one without Use', () => {
    expect(isUsableLibrary({ ...base, published: true })).toBe(true);
    expect(isUsableLibrary({ ...base, rights: { use: false, manage: false } })).toBe(false);
  });

  it('keeps the administrator view as before: published and enabled only', () => {
    const admin = { ...base, kind: 'server_folder' as const, enabled: true, rights: { use: true, manage: true } };
    expect(isUsableLibrary(admin)).toBe(false);
    expect(isUsableLibrary({ ...admin, published: true })).toBe(true);
    expect(isUsableLibrary({ ...admin, published: true, enabled: false })).toBe(false);
  });
});
