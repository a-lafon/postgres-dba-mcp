#!/usr/bin/env node
// Runs the binary of the platform package npm installed as an optional dependency.
const { spawnSync } = require("node:child_process");

const pkg = `postgres-steward-mcp-${process.platform}-${process.arch}`;
let bin;
try {
  bin = require.resolve(`${pkg}/bin/postgres-steward-mcp${process.platform === "win32" ? ".exe" : ""}`);
} catch {
  console.error(
    `postgres-steward-mcp: no binary for ${process.platform} ${process.arch} (package ${pkg} is not installed).\n` +
      "Other ways to install: https://github.com/a-lafon/postgres-steward-mcp#install",
  );
  process.exit(1);
}
// The variable tells setup to register this npm package (npx) rather than the path of a cached binary.
const r = spawnSync(bin, process.argv.slice(2), {
  stdio: "inherit",
  env: { ...process.env, POSTGRES_STEWARD_MCP_LAUNCHER: "npm" },
});
if (r.error) throw r.error;
process.exit(r.status ?? 1);
