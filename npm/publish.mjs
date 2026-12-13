// Publishes @slsv/cli for one release: a package per platform binary that goreleaser built
// (from its dist/artifacts.json), then the @slsv/cli wrapper depending on all of them.
// Usage: node npm/publish.mjs <version> <artifacts.json> [--dry-run]
import { execFileSync } from "node:child_process";
import { chmodSync, copyFileSync, cpSync, mkdirSync, mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";

const [version, artifacts, ...flags] = process.argv.slice(2);
if (!version || !artifacts) throw new Error("usage: node npm/publish.mjs <version> <artifacts.json> [--dry-run]");
const dry = flags.includes("--dry-run");
const os = { darwin: "darwin", linux: "linux" };
const cpu = { amd64: "x64", arm64: "arm64" };
const root = dirname(artifacts) + "/..";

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
for (const a of JSON.parse(readFileSync(artifacts, "utf8"))) {
  if (a.type !== "Binary" || !os[a.goos] || !cpu[a.goarch]) continue;
  const name = `@slsv/cli-${os[a.goos]}-${cpu[a.goarch]}`;
  const dir = mkdtempSync(join(tmpdir(), "slsv-npm-"));
  mkdirSync(join(dir, "bin"));
  copyFileSync(join(root, a.path), join(dir, "bin", "slsv"));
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
