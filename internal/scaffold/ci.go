package scaffold

import "strings"

// ciWorkflows are the GitHub Actions workflows every new app starts with: deploy main to prod,
// and a throwaway pr-<n> stage per pull request. AWS access is GitHub OIDC (no stored keys):
// see docs/guides/ci.md.
func ciWorkflows(pm string) map[string]string {
	setup := map[string]string{
		"pnpm": "      - uses: pnpm/action-setup@v4\n",
		"bun":  "      - uses: oven-sh/setup-bun@v2\n",
		"yarn": "      - run: corepack enable\n",
	}[pm]
	install := map[string]string{
		"pnpm": "pnpm install --frozen-lockfile",
		"bun":  "bun install --frozen-lockfile",
		"yarn": "yarn install --immutable",
	}[pm]
	if install == "" {
		install = "npm ci"
	}
	steps := `    steps:
      - uses: actions/checkout@v4
      - uses: actions/setup-node@v4
        with:
          node-version: 24
` + setup + `      - run: ` + install + `
      - run: npm i -g @slsv/cli
      - uses: aws-actions/configure-aws-credentials@v4
        with:
          role-to-assume: ${{ vars.AWS_ROLE_ARN }}
          aws-region: ${{ vars.AWS_REGION || 'us-east-1' }}
`
	// Secrets: add each name from slsv.yml `secrets:` under env, from GitHub secrets.
	env := `        env:
          # STRIPE_KEY: ${{ secrets.STRIPE_KEY }}
          CLOUDFLARE_API_TOKEN: ${{ secrets.CLOUDFLARE_API_TOKEN }}
`
	return map[string]string{
		".github/workflows/deploy.yml": `name: Deploy

on:
  push:
    branches: [main]

permissions:
  id-token: write # GitHub OIDC -> AWS role
  contents: read

concurrency: deploy-prod # never two deploys of one stage at once

jobs:
  deploy:
    runs-on: ubuntu-latest
    environment: prod
` + steps + `      - run: slsv deploy --stage prod
` + env,
		".github/workflows/preview.yml": `name: Preview

# Every pull request gets its own stage, pr-<number>, destroyed when the PR closes.
on:
  pull_request:
    types: [opened, synchronize, reopened, closed]

permissions:
  id-token: write
  contents: read

concurrency: preview-${{ github.event.number }}

jobs:
  deploy:
    if: github.event.action != 'closed'
    runs-on: ubuntu-latest
` + steps + `      - run: slsv deploy --stage pr-${{ github.event.number }}
` + env + `
  destroy:
    if: github.event.action == 'closed'
    runs-on: ubuntu-latest
` + strings.Replace(steps, "      - run: "+install+"\n", "", 1) + `      - run: slsv destroy --stage pr-${{ github.event.number }} --allow-delete
` + env,
	}
}
