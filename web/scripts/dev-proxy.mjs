import { spawnSync } from 'node:child_process';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const webDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const viteBin = path.join(
  webDir,
  'node_modules',
  '.bin',
  process.platform === 'win32' ? 'vite.cmd' : 'vite',
);

const result = spawnSync(viteBin, process.argv.slice(2), {
  cwd: webDir,
  stdio: 'inherit',
  env: {
    ...process.env,
    VITE_API_MODE: 'proxy',
  },
  shell: process.platform === 'win32',
});

if (result.error) {
  console.error(`dev-proxy: failed to start vite: ${result.error.message}`);
  process.exit(1);
}
process.exit(result.status ?? 1);
