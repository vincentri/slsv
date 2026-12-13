// Package slsv holds files compiled into the slsv binary.
package slsv

import "embed"

// Demo is the reference app `slsv init --demo` scaffolds. Listed file by file so installed
// node_modules never end up in the binary.
// ponytail: moves with the demo when the TS CLI goes (SLSV-19).
//
//go:embed packages/cli/templates/demo/.env.example packages/cli/templates/demo/.env.prod.example
//go:embed packages/cli/templates/demo/.gitignore packages/cli/templates/demo/AGENTS.md
//go:embed packages/cli/templates/demo/package.json packages/cli/templates/demo/pnpm-workspace.yaml
//go:embed packages/cli/templates/demo/schema.sql packages/cli/templates/demo/slsv.yml
//go:embed packages/cli/templates/demo/tsconfig.json packages/cli/templates/demo/vitest.config.ts
//go:embed packages/cli/templates/demo/backend packages/cli/templates/demo/test
//go:embed packages/cli/templates/demo/frontend/src packages/cli/templates/demo/frontend/index.html
//go:embed packages/cli/templates/demo/frontend/package.json packages/cli/templates/demo/frontend/pnpm-workspace.yaml
//go:embed packages/cli/templates/demo/frontend/tsconfig.json packages/cli/templates/demo/frontend/vite.config.ts
var Demo embed.FS

// DemoRoot is Demo's top folder.
const DemoRoot = "packages/cli/templates/demo"

// SDKPackage is the Node SDK's package.json: init pins the SDK version from it.
//
//go:embed packages/sdk/package.json
var SDKPackage []byte
