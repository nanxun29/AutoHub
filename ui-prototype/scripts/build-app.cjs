const path = require('node:path');
const { spawnSync } = require('node:child_process');

const manifest = require.resolve('@umijs/max/package.json');
const cli = path.resolve(path.dirname(manifest), require(manifest).bin.max);
const result = spawnSync(process.execPath, [cli, 'build'], {
  stdio: 'inherit',
  env: { ...process.env, AUTOHUB_MODE: 'app' },
});
if (result.error) throw result.error;
process.exitCode = result.status ?? 1;
