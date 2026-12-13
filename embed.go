// Package slsv holds files compiled into the slsv binary.
package slsv

import "embed"

// Demo is the reference app `slsv init --demo` scaffolds. Listed file by file so installed
// node_modules never end up in the binary.
//
//go:embed templates/demo/.env.example templates/demo/.env.prod.example
//go:embed templates/demo/.gitignore templates/demo/AGENTS.md
//go:embed templates/demo/package.json templates/demo/pnpm-workspace.yaml
//go:embed templates/demo/schema.sql templates/demo/slsv.yml
//go:embed templates/demo/tsconfig.json templates/demo/vitest.config.ts
//go:embed templates/demo/backend templates/demo/test
//go:embed templates/demo/frontend/src templates/demo/frontend/index.html
//go:embed templates/demo/frontend/package.json templates/demo/frontend/pnpm-workspace.yaml
//go:embed templates/demo/frontend/tsconfig.json templates/demo/frontend/vite.config.ts
var Demo embed.FS

// DemoRoot is Demo's top folder.
const DemoRoot = "templates/demo"

// SDKPackage is the Node SDK's package.json: init pins the SDK version from it.
//
//go:embed sdks/node/package.json
var SDKPackage []byte
