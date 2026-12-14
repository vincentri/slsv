# CLI rewritten in Go; SDKs per handler language

The CLI was TypeScript, which made Node a hard requirement even for teams whose handlers will be written in Python or Go once those SDKs exist. We rewrote the CLI in Go: one fast, light binary that is the same tool whatever language the handlers use, with first-class access to the Pulumi Automation API and esbuild's Go API. SDKs stay in their handler's language (`sdks/node` today), so the repo is deliberately two-language.

## Consequences

- No users existed, so this was a clean break: no compatibility layer for the old `slsv.yml`, and the TS CLI is deleted once the Go CLI reaches parity.
- `npm i -g @slsv/cli` keeps working through a thin npm wrapper around the platform binaries; the release also publishes GitHub releases and a Homebrew tap.
- macOS and Linux only (x64, arm64): the dev loop manages site dev servers with Unix process groups. Windows users run slsv in WSL.
