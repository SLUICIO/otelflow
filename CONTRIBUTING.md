# Contributing to OTelFlow

Thanks for wanting to help. This document covers the local setup, the shape
of the codebase, and what a good pull request looks like.

## Development setup

You need Go 1.24+ and Node 22+ (Go is needed even for frontend work — the
validation engine is compiled to WebAssembly and runs in the browser).

```sh
cd web
npm install
npm run dev   # auto-builds the WASM validator, serves on :5173
```

`go run ./cmd/server` is only needed when working on the REST API.

Before opening a PR, make sure both of these pass — CI runs the same:

```sh
go build ./... && go vet ./... && go test ./...
cd web && npm test && npm run build
```

## Project layout

```
cmd/server/           Go HTTP server (API + serves web/dist in production)
internal/registry/    Version-aware component catalog (embedded JSON)
internal/validate/    Semantic validation engine (yaml.v3 AST, line numbers)
internal/api/         REST endpoints
web/src/lib/          Config parsing (graph model) and comment-preserving YAML edits
web/src/components/   Editor, flow graph, dialogs, schema-driven forms
```

## Common contributions

**The component catalog** is generated, not hand-written: `cmd/registry-gen`
derives component presence per version, signals, stability, type renames and
core/contrib membership from the collector repositories
(`GITHUB_TOKEN=$(gh auth token) go run ./cmd/registry-gen`). Don't edit
`generated.json` by hand. The supported version grid lives in one place —
the `versions` list in `internal/registry/data/components.json` — and the
scheduled registry-refresh workflow appends new collector releases and opens
a pull request automatically; to do it manually, append the version there
and re-run the generator.

**Adding or improving a component schema** — edit the curated overlay,
`internal/registry/data/components.json`. Overlay entries contribute the
config schema (drives both validation and the GUI form), the description
and deprecation guidance; availability and distribution data come from the
generated file. Rebuild the WASM validator to see changes in the app
(`npm run build:wasm` in `web/`).

Schemas are simplified JSON Schema (`type` is one of object, map, array, string, int, number, bool, duration). Beyond the usual keywords, a field can carry `added` and `removed` (collector versions it exists in, like a component's), `anyOf` (other shapes the collector also accepts, each optionally with its own `added`, e.g. `headers` as a list of name/value pairs from v0.139.0), `caseInsensitive` on an enum, `maxProperties`, and `omittedFromEffective` for a field the collector leaves out of the effective configuration it reports (see `validate.Options.Effective`). Check a schema against what the collector really writes with `otelcol-contrib print-config --config <file>` and `otelflow validate -effective`.

**Adding a validation rule** — extend `internal/validate/validate.go` and add
a table-driven case to `validate_test.go`. Every diagnostic needs a clear
message, and a hint when there is an obvious fix. Errors mean the collector
would reject the config; warnings mean it starts but something is off.

A check the collector makes in a component's `Validate()` that a field schema cannot express, one field against another or against a default left in place, goes in `internal/validate/rules.go`, keyed by the component's current type name and gated on the collector versions that have it. Add a case to `TestComponentRules` and check it with `otelcol-contrib validate --config <file>` on the versions it names.

**UI changes** — follow the Sluicio design guidelines: colors come from the
tokens in `web/src/styles.css` (never hex in components), soft/ink pairs
travel together, red only ever means broken, sentence case everywhere except
pills. Every interactive element must show the focus ring on
`:focus-visible`.

## Pull requests

- Keep PRs focused; separate refactors from behavior changes.
- New behavior comes with tests (Go) or a note on how it was verified (UI).
- CI must be green: Go build/vet/test and the frontend type-check/build.
- Write messages and UI copy in the project voice: calm, precise, honest —
  say what things do, and state consequences in destructive confirmations.

## License

By contributing you agree that your contributions are licensed under the
Apache License 2.0, the same license as the project.
