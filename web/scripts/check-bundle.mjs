import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const FORBIDDEN_PATHS = [
  /mockServiceWorker/i,
  /(?:^|\/)design(?:\/|$)/i,
  /wireframes\.css$/i,
  /preview\.html$/i,
];

const FORBIDDEN_CONTENT_PATTERNS = [
  { name: 'mockServiceWorker', re: /mockServiceWorker/ },
  { name: 'msw/browser', re: /msw\/browser/ },
  { name: 'src/mock', re: /src\/mock/ },
  { name: 'X-Motif-Mock-Fault', re: /X-Motif-Mock-Fault/i },
  { name: 'wf-bar', re: /wf-bar/ },
  { name: 'wireframes.css', re: /wireframes\.css/ },
  { name: 'preview.html', re: /preview\.html/ },
];

const EXTERNAL_URL_RE = /https?:\/\/[^\s"'`)<>]+/gi;
const CDN_OR_FONT_HOST_RE =
  /^https?:\/\/(?:fonts\.googleapis\.com|fonts\.gstatic\.com|cdn\.jsdelivr\.net|unpkg\.com|cdnjs\.cloudflare\.com|use\.typekit\.net|kit\.fontawesome\.com|esm\.sh|cdn\.skypack\.dev)(?:\/|$)/i;

const TEXT_EXTENSIONS = new Set([
  '.html',
  '.js',
  '.mjs',
  '.cjs',
  '.css',
  '.svg',
  '.json',
  '.txt',
  '.map',
]);

export function findBundleViolations(files) {
  const violations = [];

  for (const file of files) {
    const relPath = file.path.replace(/\\/g, '/');

    for (const pattern of FORBIDDEN_PATHS) {
      if (pattern.test(relPath)) {
        violations.push({
          file: relPath,
          rule: 'forbidden-bundle-file',
          detail: `Forbidden file path in bundle: ${relPath}`,
        });
      }
    }

    if (typeof file.content !== 'string') {
      continue;
    }

    for (const { name, re } of FORBIDDEN_CONTENT_PATTERNS) {
      if (re.test(file.content)) {
        violations.push({
          file: relPath,
          rule: 'forbidden-bundle-content',
          detail: `Forbidden reference "${name}" found in ${relPath}`,
        });
      }
    }

    const ext = path.posix.extname(relPath).toLowerCase();
    if (ext === '.html' || ext === '.css') {
      for (const match of file.content.matchAll(EXTERNAL_URL_RE)) {
        violations.push({
          file: relPath,
          rule: 'no-external-url',
          detail: `External URL "${match[0]}" is forbidden in ${relPath}`,
        });
      }
    } else if (ext === '.js' || ext === '.mjs') {
      for (const match of file.content.matchAll(EXTERNAL_URL_RE)) {
        if (CDN_OR_FONT_HOST_RE.test(match[0])) {
          violations.push({
            file: relPath,
            rule: 'no-external-cdn-url',
            detail: `External CDN/font URL "${match[0]}" is forbidden in ${relPath}`,
          });
        }
      }
    }
  }

  return violations;
}

function collectBundleFiles(distDir, rootDir = distDir) {
  const entries = fs.readdirSync(distDir, { withFileTypes: true });
  const files = [];
  for (const entry of entries) {
    const fullPath = path.join(distDir, entry.name);
    if (entry.isDirectory()) {
      files.push(...collectBundleFiles(fullPath, rootDir));
    } else if (entry.isFile()) {
      const relPath = path.relative(rootDir, fullPath).replace(/\\/g, '/');
      const ext = path.extname(entry.name).toLowerCase();
      const content = TEXT_EXTENSIONS.has(ext) ? fs.readFileSync(fullPath, 'utf8') : null;
      files.push({ path: relPath, content });
    }
  }
  return files.sort((a, b) => a.path.localeCompare(b.path));
}

function main() {
  const webDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
  const distDir = path.join(webDir, 'dist');

  if (!fs.existsSync(distDir)) {
    console.error(`check-bundle: dist directory does not exist at ${distDir}`);
    process.exit(2);
  }

  const files = collectBundleFiles(distDir);
  if (files.length === 0) {
    console.error(`check-bundle: dist directory is empty at ${distDir}`);
    process.exit(2);
  }

  const violations = findBundleViolations(files);
  if (violations.length > 0) {
    for (const v of violations) {
      console.error(`${v.file}: [${v.rule}] ${v.detail}`);
    }
    console.error(`check-bundle: ${violations.length} violation(s) found`);
    process.exit(1);
  }

  console.log(`check-bundle: ${files.length} bundle file(s) OK`);
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  main();
}
