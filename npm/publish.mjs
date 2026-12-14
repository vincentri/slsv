// Publishes @slsv/cli for one release: a package per platform binary (from the release's
// slsv_<os>_<arch>.tar.gz archives in <dist>), then the @slsv/cli wrapper depending on all of them.
// Usage: node npm/publish.mjs <version> <dist> [--dry-run]
import { execFileSync } from "node:child_process";
import { chmodSync, cpSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

const [version, dist, ...flags] = process.argv.slice(2);
if (!version || !dist) throw new Error("usage: node npm/publish.mjs <version> <dist> [--dry-run]");
const dry = flags.includes("--dry-run");
const os = { darwin: "darwin", linux: "linux" };
const cpu = { amd64: "x64", arm64: "arm64" };

const published = (name) => {
  try {
    return execFileSync("npm", ["view", `${name}@${version}`, "version"], { encoding: "utf8" }).trim() === version;
  } catch {
    return false;
  }
};
const publish = (dir, name) => {
  if (!dry && published(name)) return console.log(`${name}@${version} already published`);
  execFileSync("npm", ["publish", "--access", "public", ...(dry ? ["--dry-run"] : [])], { cwd: dir, stdio: "inherit" });
};

const platforms = {};
for (const archive of readdirSync(dist)) {
  const m = archive.match(/^slsv_(\w+)_(\w+)\.tar\.gz$/);
  if (!m || !os[m[1]] || !cpu[m[2]]) continue;
  const a = { goos: m[1], goarch: m[2] };
  const name = `@slsv/cli-${os[a.goos]}-${cpu[a.goarch]}`;
  const dir = mkdtempSync(join(tmpdir(), "slsv-npm-"));
  mkdirSync(join(dir, "bin"));
  execFileSync("tar", ["xzf", join(dist, archive), "-C", join(dir, "bin"), "slsv"]);
  chmodSync(join(dir, "bin", "slsv"), 0o755);
  writeFileSync(
    join(dir, "package.json"),
    JSON.stringify(
      { name, version, description: `slsv binary for ${a.goos}-${a.goarch}`, license: "MIT",
        repository: { type: "git", url: "git+https://github.com/vincentri/slsv.git" },
        os: [os[a.goos]], cpu: [cpu[a.goarch]], files: ["bin"] },
      null, 2,
    ),
  );
  publish(dir, name);
  platforms[name] = version;
}
if (Object.keys(platforms).length !== 4) throw new Error(`expected 4 platform binaries, got ${Object.keys(platforms)}`);

const dir = mkdtempSync(join(tmpdir(), "slsv-npm-"));
cpSync(new URL("./cli", import.meta.url).pathname, dir, { recursive: true });
const pkg = JSON.parse(readFileSync(join(dir, "package.json"), "utf8"));
writeFileSync(join(dir, "package.json"), JSON.stringify({ ...pkg, version, optionalDependencies: platforms }, null, 2));
publish(dir, "@slsv/cli");
