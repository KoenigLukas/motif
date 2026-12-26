import crypto from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

// Canonical SHA-256 of Apache-2.0 text with LF line endings (matches server/tools/licensefile/main.go).
export const APACHE_20_SHA256 =
  'cfc7749b96f63bd31c3c42b5c471bf756814053e847c10f3eb003417bc523d30';

// ADR 0018 allow-list for bundled/linked production code.
export const ALLOWED_LICENSES = new Set([
  'Apache-2.0',
  'MIT',
  'BSD-2-Clause',
  'BSD-3-Clause',
  'ISC',
  '0BSD',
  'MPL-2.0',
]);

export function sha256NormalizedLf(text) {
  const normalized = text.replace(/\r\n/g, '\n');
  return crypto.createHash('sha256').update(normalized, 'utf8').digest('hex');
}

function tokenizeSpdx(expr) {
  const tokens = [];
  let i = 0;
  while (i < expr.length) {
    const ch = expr[i];
    if (/\s/.test(ch)) {
      i += 1;
      continue;
    }
    if (ch === '(' || ch === ')') {
      tokens.push(ch);
      i += 1;
      continue;
    }
    let end = i;
    while (end < expr.length && !/[\s()]/.test(expr[end])) {
      end += 1;
    }
    tokens.push(expr.slice(i, end));
    i = end;
  }
  return tokens;
}

export function isSpdxExpressionAllowed(expr) {
  if (typeof expr !== 'string' || expr.trim() === '') {
    return false;
  }
  const tokens = tokenizeSpdx(expr.trim());
  if (tokens.length === 0) {
    return false;
  }
  let pos = 0;

  function parseOr() {
    let left = parseAnd();
    while (pos < tokens.length && tokens[pos] === 'OR') {
      pos += 1;
      const right = parseAnd();
      left = left || right;
    }
    return left;
  }

  function parseAnd() {
    let left = parsePrimary();
    while (pos < tokens.length && tokens[pos] === 'AND') {
      pos += 1;
      const right = parsePrimary();
      left = left && right;
    }
    return left;
  }

  function parsePrimary() {
    if (pos >= tokens.length) {
      throw new Error(`Unexpected end of SPDX expression "${expr}"`);
    }
    const tok = tokens[pos];
    if (tok === '(') {
      pos += 1;
      const inner = parseOr();
      if (tokens[pos] !== ')') {
        throw new Error(`Unclosed "(" in SPDX expression "${expr}"`);
      }
      pos += 1;
      return inner;
    }
    if (tok === ')' || tok === 'AND' || tok === 'OR' || tok === 'WITH') {
      throw new Error(`Unexpected token "${tok}" in SPDX expression "${expr}"`);
    }
    pos += 1;
    if (pos < tokens.length && tokens[pos] === 'WITH') {
      pos += 1;
      if (pos >= tokens.length) {
        throw new Error(`Missing exception after WITH in SPDX expression "${expr}"`);
      }
      pos += 1;
      return false;
    }
    return ALLOWED_LICENSES.has(tok);
  }

  try {
    const allowed = parseOr();
    return pos === tokens.length && allowed;
  } catch {
    return false;
  }
}

export function checkProductionLicenses(lockfile) {
  const packages = lockfile?.packages;
  if (!packages || typeof packages !== 'object') {
    throw new Error('package-lock.json is missing top-level "packages" map');
  }

  const checked = [];
  const violations = [];

  for (const [pkgPath, meta] of Object.entries(packages)) {
    if (pkgPath === '') {
      continue;
    }
    if (!meta || typeof meta !== 'object') {
      violations.push({ pkgPath, version: 'unknown', license: 'UNKNOWN' });
      continue;
    }
    if (meta.dev === true || meta.devOptional === true) {
      continue;
    }

    const license = typeof meta.license === 'string' ? meta.license.trim() : '';
    const version = typeof meta.version === 'string' ? meta.version : 'unknown';
    checked.push({ pkgPath, version, license });

    if (!isSpdxExpressionAllowed(license)) {
      violations.push({
        pkgPath,
        version,
        license: license || 'MISSING',
      });
    }
  }

  return { checkedCount: checked.length, violations };
}

function main() {
  const webDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
  const licensePath = path.resolve(webDir, '..', 'LICENSE');
  const lockfilePath = path.join(webDir, 'package-lock.json');

  if (!fs.existsSync(licensePath)) {
    console.error(`check-licenses: missing repository LICENSE at ${licensePath}`);
    process.exit(2);
  }
  const licenseText = fs.readFileSync(licensePath, 'utf8');
  const digest = sha256NormalizedLf(licenseText);
  if (digest !== APACHE_20_SHA256) {
    console.error(
      `check-licenses: ${licensePath} is not the unmodified Apache-2.0 text (sha256 ${digest})`,
    );
    process.exit(1);
  }

  if (!fs.existsSync(lockfilePath)) {
    console.error(`check-licenses: missing ${lockfilePath}`);
    process.exit(2);
  }
  const lockfile = JSON.parse(fs.readFileSync(lockfilePath, 'utf8'));
  const { checkedCount, violations } = checkProductionLicenses(lockfile);

  if (violations.length > 0) {
    for (const v of violations) {
      console.error(
        `check-licenses: disallowed or unknown license for ${v.pkgPath}@${v.version}: ${v.license}`,
      );
    }
    process.exit(1);
  }

  console.log(
    `check-licenses: LICENSE is Apache-2.0; ${checkedCount} production package(s) OK`,
  );
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  main();
}
