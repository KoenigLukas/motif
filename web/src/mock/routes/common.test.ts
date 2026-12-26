import { describe, expect, it } from 'vitest';
import { nameDescriptionProblems, nameDescriptionShapeProblems } from './common';

const LIMITS = { nameMax: 5, descriptionMax: 8 };

describe('nameDescriptionShapeProblems', () => {

  it('calls a null name required and any other non-string a type problem, in member order', () => {
    expect(nameDescriptionShapeProblems({ name: null, description: 3 })).toEqual([
      { field: '/name', problem: 'required' },
      { field: '/description', problem: 'invalid_type' },
    ]);
    expect(nameDescriptionShapeProblems({ name: 7 })).toEqual([
      { field: '/name', problem: 'invalid_type' },
    ]);
  });
});

describe('nameDescriptionProblems', () => {

  it('reports a blank name as too_short and a long one as too_long, on the trimmed text', () => {
    expect(nameDescriptionProblems({ name: '   ' }, LIMITS).problems).toEqual([
      { field: '/name', problem: 'too_short' },
    ]);
    expect(nameDescriptionProblems({ name: ' 123456 ' }, LIMITS).problems).toEqual([
      { field: '/name', problem: 'too_long' },
    ]);
    expect(nameDescriptionProblems({ name: ' 12345 ' }, LIMITS).problems).toEqual([]);
  });

  // Verifies: BUG-024 (L-01): limits count code points, as the server does.
  it('counts code points, so an emoji name at the limit passes and one over is refused', () => {
    const emoji = '\u{1F3B5}';
    expect(nameDescriptionProblems({ name: emoji.repeat(5) }, LIMITS).problems).toEqual([]);
    expect(nameDescriptionProblems({ name: emoji.repeat(6) }, LIMITS).problems).toEqual([
      { field: '/name', problem: 'too_long' },
    ]);
    expect(nameDescriptionProblems({ description: emoji.repeat(8) }, LIMITS).problems).toEqual([]);
    expect(nameDescriptionProblems({ description: emoji.repeat(9) }, LIMITS).problems).toEqual([
      { field: '/description', problem: 'too_long' },
    ]);
  });

  it('reports a description over its limit, untrimmed, and reads empty and non-string as null', () => {
    expect(nameDescriptionProblems({ description: '123456789' }, LIMITS).problems).toEqual([
      { field: '/description', problem: 'too_long' },
    ]);
    expect(nameDescriptionProblems({ description: '12345678' }, LIMITS).description).toBe('12345678');
    expect(nameDescriptionProblems({ description: '' }, LIMITS).description).toBeNull();
    expect(nameDescriptionProblems({ description: 4 }, LIMITS).description).toBeNull();
  });
});
