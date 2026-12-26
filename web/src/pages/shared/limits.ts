/**
 * The length limits of a name and a description, declared once for every dialog that edits them
 * (contracts/openapi/common.yaml, schemas `Name` maxLength 100 and `Description` maxLength 1000).
 * Lengths are counted as `.length` (UTF-16 units), as before; counting code points is BUG-024.
 */
export const NAME_MAX = 100;
export const DESCRIPTION_MAX = 1000;
