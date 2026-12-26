import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import openapiTS, { astToString } from 'openapi-typescript';
import YAML from 'yaml';

const WEB_DIR = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const CONTRACTS_DIR = path.resolve(WEB_DIR, '..', 'contracts', 'openapi');
const APP_API_PATH = path.join(CONTRACTS_DIR, 'app-api.yaml');
const COMMON_YAML_PATH = path.join(CONTRACTS_DIR, 'common.yaml');

const APP_API_HEADER =
  '/* Code generated from contracts/openapi/app-api.yaml. DO NOT EDIT. */\n';
const ERROR_CODES_HEADER =
  '/* Code generated from contracts/openapi/common.yaml. DO NOT EDIT. */\n';

function parseArgs(argv) {
  let outDir = path.join(WEB_DIR, 'src', 'api', 'generated');
  let check = false;

  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i];
    if (arg === '--check') {
      check = true;
    } else if (arg === '--out-dir') {
      const next = argv[i + 1];
      if (!next) {
        throw new Error('--out-dir requires a path argument');
      }
      outDir = path.resolve(process.cwd(), next);
      i += 1;
    } else if (arg.startsWith('--out-dir=')) {
      outDir = path.resolve(process.cwd(), arg.slice('--out-dir='.length));
    } else {
      throw new Error(`Unknown argument: ${arg}`);
    }
  }

  return { outDir, check };
}

export function extractErrorCodes(commonYamlText) {
  const doc = YAML.parse(commonYamlText);
  const oneOf = doc?.components?.schemas?.ErrorCode?.oneOf;
  if (!Array.isArray(oneOf) || oneOf.length === 0) {
    throw new Error('contracts/openapi/common.yaml: missing components.schemas.ErrorCode.oneOf');
  }

  const seen = new Set();
  const entries = [];
  for (const item of oneOf) {
    const code = item?.const;
    const status = item?.['x-motif-status'];
    if (typeof code !== 'string' || !/^[a-z][a-z0-9_]*$/.test(code)) {
      throw new Error(`Invalid ErrorCode const value: ${JSON.stringify(code)}`);
    }
    if (seen.has(code)) {
      throw new Error(`Duplicate ErrorCode: ${code}`);
    }
    if (!Number.isInteger(status) || status < 400 || status > 599) {
      throw new Error(`Invalid x-motif-status for ErrorCode ${code}: ${JSON.stringify(status)}`);
    }
    seen.add(code);
    entries.push({ code, status });
  }

  return entries;
}

export function renderErrorCodesTs(entries) {
  const codeLines = entries.map((entry) => `  '${entry.code}',`).join('\n');
  const statusLines = entries.map((entry) => `  ${entry.code}: ${entry.status},`).join('\n');
  return (
    `${ERROR_CODES_HEADER}` +
    `export const ERROR_CODES = [\n${codeLines}\n] as const;\n\n` +
    `export type ErrorCode = (typeof ERROR_CODES)[number];\n\n` +
    `export const ERROR_CODE_STATUS = {\n${statusLines}\n} as const satisfies Record<ErrorCode, number>;\n`
  );
}

async function generateInto(outDir) {
  const commonText = fs.readFileSync(COMMON_YAML_PATH, 'utf8');
  const entries = extractErrorCodes(commonText);
  const errorCodesTs = renderErrorCodesTs(entries);

  const ast = await openapiTS(pathToFileURL(APP_API_PATH));
  const appApiBody = astToString(ast).replace(/\r\n/g, '\n');
  const appApiTs = `${APP_API_HEADER}${appApiBody}`;

  fs.mkdirSync(outDir, { recursive: true });
  fs.writeFileSync(path.join(outDir, 'app-api.ts'), appApiTs, 'utf8');
  fs.writeFileSync(path.join(outDir, 'error-codes.ts'), errorCodesTs, 'utf8');

  return { count: entries.length, files: ['app-api.ts', 'error-codes.ts'] };
}

function compareDirectories(expectedDir, actualDir) {
  if (!fs.existsSync(actualDir)) {
    return [`${actualDir} (directory does not exist)`];
  }

  const expectedFiles = fs.readdirSync(expectedDir).sort();
  const actualFiles = fs.readdirSync(actualDir).sort();
  const expectedSet = new Set(expectedFiles);
  const actualSet = new Set(actualFiles);
  const drifted = [];

  for (const name of expectedFiles) {
    if (!actualSet.has(name)) {
      drifted.push(`${name} (missing)`);
      continue;
    }
    const expectedBuf = fs.readFileSync(path.join(expectedDir, name));
    const actualBuf = fs.readFileSync(path.join(actualDir, name));
    if (!expectedBuf.equals(actualBuf)) {
      drifted.push(`${name} (differs from contracts)`);
    }
  }

  for (const name of actualFiles) {
    if (!expectedSet.has(name)) {
      drifted.push(`${name} (unexpected extra file)`);
    }
  }

  return drifted;
}

async function main() {
  const { outDir, check } = parseArgs(process.argv.slice(2));

  if (!check) {
    const result = await generateInto(outDir);
    console.log(
      `generate-api: wrote ${result.files.join(', ')} (${result.count} error codes) to ${outDir}`,
    );
    return;
  }

  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'motif-gen-check-'));
  try {
    const result = await generateInto(tmpDir);
    const drifted = compareDirectories(tmpDir, outDir);
    if (drifted.length > 0) {
      console.error('generate-api: generated files are out of date:');
      for (const item of drifted) {
        console.error(`  - ${item}`);
      }
      process.exitCode = 1;
      return;
    }
    console.log(
      `generate-api: ${result.files.join(', ')} (${result.count} error codes) up to date`,
    );
  } finally {
    fs.rmSync(tmpDir, { recursive: true, force: true });
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) {
  await main();
}
