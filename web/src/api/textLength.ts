/**
 * Length in Unicode code points, the unit of JSON Schema `minLength` and `maxLength` and the unit
 * the server counts, not UTF-16 code units.
 */
export function codePointLength(value: string): number {
  return [...value].length;
}
