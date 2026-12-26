import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const OUTLINE_SUPPRESSION_RE =
  /(?:^|[;{\s])outline\s*:\s*(none|0(?:\s*(?:px|rem|em|%))?)(?=\s*(?:;|!important|\}|$))/gi;
const PRIMITIVE_COLOR_RE = /--motif-color-(?:neutral|teal|green|amber|red|blue)-[\w-]+/g;

export function stripCssCommentsPreserveLines(css) {
  return css.replace(/\/\*[\s\S]*?\*\//g, (match) => match.replace(/[^\n]/g, ' '));
}

function lineNumberAt(text, index) {
  let line = 1;
  for (let i = 0; i < index; i += 1) {
    if (text.charCodeAt(i) === 10) {
      line += 1;
    }
  }
  return line;
}

export function findCssViolations(cssContent, filePath) {
  const stripped = stripCssCommentsPreserveLines(cssContent);
  const violations = [];

  for (const match of stripped.matchAll(OUTLINE_SUPPRESSION_RE)) {
    violations.push({
      file: filePath,
      line: lineNumberAt(stripped, match.index ?? 0),
      rule: 'no-outline-none',
      detail: `Forbidden focus suppression "${match[0].trim()}" (accessibility.md A3)`,
    });
  }

  for (const match of stripped.matchAll(PRIMITIVE_COLOR_RE)) {
    violations.push({
      file: filePath,
      line: lineNumberAt(stripped, match.index ?? 0),
      rule: 'semantic-tokens-only',
      detail: `Forbidden primitive color token "${match[0]}" (tokens/README.md)`,
    });
  }

  return violations;
}

function collectCssFiles(dir) {
  if (!fs.existsSync(dir)) {
    return [];
  }
  const results = [];
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const fullPath = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      results.push(...collectCssFiles(fullPath));
    } else if (entry.isFile() && entry.name.endsWith('.css')) {
      results.push(fullPath);
    }
  }
  return results.sort();
}

export function checkCssDirectory(srcDir) {
  const files = collectCssFiles(srcDir);
  const violations = [];
  for (const file of files) {
    const content = fs.readFileSync(file, 'utf8');
    const relPath = path.relative(path.resolve(srcDir, '..'), file).replace(/\\/g, '/');
    violations.push(...findCssViolations(content, relPath));
  }
  return { fileCount: files.length, violations };
}

function main() {
  const webDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
  const srcDir = path.join(webDir, 'src');
  const { fileCount, violations } = checkCssDirectory(srcDir);

  if (violations.length > 0) {
    for (const v of violations) {
      console.error(`${v.file}:${v.line}: [${v.rule}] ${v.detail}`);
    }
    console.error(`check-css-focus: ${violations.length} violation(s) found`);
    process.exit(1);
  }

  console.log(`check-css-focus: ${fileCount} CSS file(s) OK`);
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  main();
}
