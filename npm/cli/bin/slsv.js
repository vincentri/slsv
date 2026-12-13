#!/usr/bin/env node
// Runs the slsv binary from the platform package npm installed alongside this one
// (optionalDependencies filtered by os/cpu).
const { spawnSync } = require("node:child_process");

const pkg = `@slsv/cli-${process.platform}-${process.arch}`;
let bin;
try {
  bin = require.resolve(`${pkg}/bin/slsv`);
} catch {
  console.error(
    `slsv: no binary for ${process.platform}-${process.arch} (${pkg} isn't installed).\n` +
      `Supported: macOS and Linux on x64/arm64. If you installed with --no-optional, reinstall without it.`,
  );
  process.exit(1);
}
const r = spawnSync(bin, process.argv.slice(2), { stdio: "inherit" });
if (r.error) throw r.error;
process.exit(r.status ?? 1);
