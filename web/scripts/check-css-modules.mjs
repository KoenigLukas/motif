// Fails when a component uses a CSS-module class (styles.name / styles['name'])
// that its stylesheet does not define (TI-034).
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const IMPORT_RE = /import\s+(\w+)\s+from\s+['"]([^'"]+\.module\.css)['"]/g;

function lineNumberAt(text, index) {
  let line = 1;
  for (let i = 0; i < index; i += 1) {
    if (text.charCodeAt(i) === 10) line += 1;
  }
  return line;
}

export function definedClasses(css) {
  const stripped = css
    .replace(/\/\*[\s\S]*?\*\//g, ' ')
    .replace(/url\([^)]*\)/g, ' ')
    .replace(/(['"])(?:\\.|(?!\1).)*\1/g, ' ');
  const names = new Set();
  for (const m of stripped.matchAll(/\.(-?[A-Za-z_][\w-]*)/g)) {
    names.add(m[1]);
  }
  return names;
}

export function findMissingClasses(source, filePath, readCss) {
  const violations = [];
  for (const imp of source.matchAll(IMPORT_RE)) {
    const [, alias, spec] = imp;
    const cssPath = path.resolve(path.dirname(filePath), spec);
    let css;
    try {
      css = readCss(cssPath);
    } catch {
      violations.push({ file: filePath, line: lineNumberAt(source, imp.index ?? 0), detail: `stylesheet ${spec} not found` });
      continue;
    }
    const defined = definedClasses(css);
    // Not preceded by a word character, `$` or `.` (so `foo.styles.x` is not a use).
    const useRe = new RegExp(`(?<![\\w$.])${alias}(?:\\.([A-Za-z_]\\w*)|\\[\\s*['"]([^'"]+)['"]\\s*\\])`, 'g');
    for (const use of source.matchAll(useRe)) {
      const name = use[1] ?? use[2];
      if (!defined.has(name)) {
        violations.push({
          file: filePath,
          line: lineNumberAt(source, use.index ?? 0),
          detail: `${alias}.${name} is not defined in ${spec}`,
        });
      }
    }
  }
  return violations;
}

function collectSources(dir) {
  const results = [];
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) results.push(...collectSources(full));
    else if (entry.isFile() && /\.tsx?$/.test(entry.name)) results.push(full);
  }
  return results.sort();
}

function main() {
  const webDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
  const srcDir = path.join(webDir, 'src');
  const violations = [];
  for (const file of collectSources(srcDir)) {
    const source = fs.readFileSync(file, 'utf8');
    if (!source.includes('.module.css')) continue;
    const rel = path.relative(webDir, file).replace(/\\/g, '/');
    for (const v of findMissingClasses(source, file, (p) => fs.readFileSync(p, 'utf8'))) {
      violations.push({ ...v, file: rel });
    }
  }
  if (violations.length > 0) {
    for (const v of violations) console.error(`${v.file}:${v.line}: ${v.detail}`);
    console.error(`check-css-modules: ${violations.length} undefined class reference(s)`);
    process.exit(1);
  }
  console.log('check-css-modules: all CSS-module class references are defined');
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  main();
}
