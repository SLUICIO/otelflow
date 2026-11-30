# OTelFlow

A visual designer for OpenTelemetry Collector configurations, by
[Sluicio](https://sluicio.com). Similar in spirit to Dash0's
[OTelBin](https://github.com/dash0hq/otelbin), with version-aware validation
and a click-to-configure component catalog.

![OTelFlow on otelflow.sluicio.com showing its default sample configuration: the YAML editor on the left, and traces, metrics and logs pipelines rendered as a live flow diagram on the right, connected by a span_metrics connector](docs/screenshot-default-config.webp)

## Purpose

Collector configurations describe your infrastructure: endpoints, service
names, pipeline topology, sometimes credentials. A tool for editing them
should not require you to hand any of that to anyone. OTelFlow is built
around that idea:

- **No accounts, no coupling.** There is no login, no IAM/IdP integration,
  and no connection to any product — including Sluicio's. The server is a
  single stateless binary; configurations live in your browser's local
  storage and share links carry the configuration inside the URL fragment,
  which never reaches a server. Analytics are off by default: an instance
  operator can opt in to cookieless page-view counting (Plausible) via the
  `PLAUSIBLE_SCRIPT_URL` environment variable — the public instance does —
  but no cookies are set, no personal data is collected, and configurations
  are never part of it.
- **Self-hosting is the point.** A public instance runs at
  <https://otelflow.sluicio.com> (the URL may change) and is free to use.
  But the reason this project exists in the open is so that nobody has to
  spread OTel configurations around the internet unnecessarily. One command
  and you are hosting it on your premises — the data is yours and yours only:

  ```sh
  podman run -d --name otelflow --pull=newer -p 7317:7317 ghcr.io/sluicio/otelflow:latest
  # docker works identically
  ```

  Validation itself runs entirely inside your browser — the Go validation
  engine is compiled to WebAssembly and ships with the frontend — so the
  configuration never leaves the page, not even to the server that hosts
  the app.
- **Independent by design.** Parts of OTelFlow will be integrated into
  [Sluicio](https://sluicio.com) itself
  ([sluicio-app](https://github.com/sluicio/sluicio-app)), but OTelFlow
  stays a standalone, Apache-2.0 licensed tool that works the same for
  everyone, Sluicio customer or not.

Paste an OpenTelemetry Collector configuration, see the pipeline flow as a live
diagram, get real-time version-aware validation, and add or edit components
(receivers, processors, exporters, extensions, connectors) through a graphical
interface that writes clean YAML back into the editor.

No login, no persistence beyond the browser's local storage.

## How OTelFlow compares to OTelBin

[OTelBin](https://github.com/dash0hq/otelbin) by Dash0 is the established
tool in this space, and a good one. The short version: **OTelBin visualizes
and validates YAML you write; OTelFlow is a designer that also writes the
YAML for you.**

|  | OTelFlow | OTelBin |
| --- | --- | --- |
| Editing | YAML editor plus a GUI that writes YAML: click-to-add components with schema-driven forms, a guided pipeline wizard, click-to-edit and remove — comment-preserving | YAML editor; the diagram is a read-only visualization |
| Validation | In your browser (WebAssembly) against a registry generated from the collector repositories — per-version component presence, signals, core/contrib distribution checks — plus curated schemas and fix hints | On OTelBin's backend against real collector distributions (core, contrib, ADOT, Splunk) — authoritative per distribution |
| Privacy | The configuration never leaves the page; share links carry the data in the URL fragment | Visualization is client-side; distribution validation sends the configuration to the backend |
| Self-hosting | One ~15 MB container, or any static file host | Self-hostable; the validation backend is a separate deployment |
| Sharing | Share links plus an embeddable read-only canvas (iframe) with a link back to the configuration | Share links |

The honest gap: validating against real collector binaries catches config
mistakes a metadata-derived registry cannot (deep struct fields, factory
defaults), and OTelBin covers the ADOT and Splunk distributions. Both are
candidates for later; the catalog itself is already derived from the
collector repositories, not curated by hand.

## Features

- **Live flow visualization** — pipelines rendered as lanes (traces / metrics /
  logs) with receivers → processors → exporters, connector edges routed across
  pipelines, and an extensions rail (dimmed when defined but not enabled).
- **Real-time validation** with line-precise diagnostics in the editor gutter
  and a problems panel: YAML syntax, unknown component types (with "did you
  mean" suggestions), undefined pipeline references, signal compatibility
  (e.g. `filelog` cannot feed a traces pipeline), connector role rules
  (must be used as both exporter and receiver), required/typed config fields,
  auth references (`auth.authenticator` must point to a defined and enabled
  extension), unused components, and secrets written in plain text
  (a password, token or credential in a URL that is not an `${env:...}`
  reference).
- **Version- and distribution-aware** — pick the collector version and
  distribution (core or contrib) in the header. Components added later
  (e.g. `filestats` in v0.77.0), removed earlier (e.g. the `jaeger`
  exporter in v0.86.0), or missing from the selected distribution are
  flagged with actionable hints; the catalog offers only what your
  selection actually ships. Deprecations (e.g. `logging` → `debug`)
  surface as warnings, and so do old type names the collector still
  accepts as deprecated aliases after a rename (e.g. `otlp` for
  `otlp_grpc`), until the release that drops the alias. The full contrib
  catalog (250+ components) is generated from the collector repositories
  themselves.
- **Click-to-add GUI** — "+" zones in each pipeline open a searchable catalog;
  picking a component generates a schema-driven form (required fields, enums,
  durations, secrets, YAML fallback for free-form blocks) and writes the
  component plus its pipeline references into the YAML, preserving comments.

  ![The Add component dialog listing the contrib catalog for v0.157.0: searchable receiver cards with signal badges, the version each component appeared in, and links to the official docs](docs/screenshot-add-component.png)
- **Click-to-edit** — select any node to inspect its docs/stability/signals,
  edit its config in a form, or remove it (references are cleaned up too).
- **Share without a database** — the Share button encodes the whole
  configuration (compressed) into the URL fragment: `#share=` links open the
  editor, `#embed=` renders a read-only pipeline canvas for iframes, with a
  link back to the full configuration. Fragments never reach the server, so
  nothing is stored anywhere.

## Architecture

```
cmd/server/           Go HTTP server (serves web/dist; REST API for tooling)
cmd/wasm/             WebAssembly build of the validator — runs in the browser
internal/registry/    Curated, version-aware component catalog (embedded JSON)
internal/validate/    Semantic validation engine (yaml.v3 AST, line numbers)
internal/api/         REST endpoints (same engine, for programmatic use)
web/                  React + TypeScript + Vite frontend
  src/lib/parse.ts      tolerant config → graph model
  src/lib/mutate.ts     comment-preserving YAML edits (yaml Document API)
  src/components/       Editor (CodeMirror), FlowGraph (SVG), catalog, forms
```

The app validates in the browser via the WASM build; it makes no API calls.
The REST endpoints remain for scripts and CI tooling. Because the frontend
is self-contained, `web/dist` can also be served by any static file host.

### API

| Endpoint | Description |
| --- | --- |
| `GET /api/meta` | Supported collector versions + default, and `features` (`edit`: the `#edit=` embed) |
| `GET /api/components?version=` | Component catalog with availability for that version |
| `POST /api/validate` | `{config, version, distribution?, effective?}` → structured diagnostics |

## Sharing and embedding

The Share button produces two things, and both work without any server-side
storage — the entire configuration travels inside the URL fragment, which
browsers never send to the server.

![The Share configuration dialog: a share link that encodes the whole configuration in the URL, embed options for what the iframe shows (visual, configuration, or both) and its theme, and the generated iframe snippet](docs/screenshot-share-config.png)

**Share links** open the configuration in the full editor:

```
https://otelflow.sluicio.com/#share=1.rVNNb9swDP0rhLfTkNlxsq2dbju...
```

The fragment format is `#share=<kind>.<data>` where `kind` `1` means the
data is a deflate-raw compressed, base64url-encoded JSON object
`{"v": "<collector version>", "c": "<yaml>"}` (`0` is the uncompressed
fallback). Links are immutable snapshots: editing the configuration
afterwards does not change what a previously shared link shows.

Add `"e": true` when the YAML is a collector's **effective configuration**, the one it reports about itself over OpAMP (or prints with `print-config`), rather than one written by hand. The collector writes that by marshalling its running configuration back out: it leaves out some fields (a `host_metrics` receiver's `scrapers`), writes every field it has with its default, and writes unset strings as `""`. With `e` set, OTelFlow skips the checks that cannot hold for such a configuration and marks it "effective config". The same option is `effective` on `POST /api/validate` and the MCP `validate_config` tool, and `-effective` on `otelflow validate`.

**Embeds** render a read-only view for other pages — same payload,
`#embed=` instead of `#share=` — with the collector version, live
validation status, and a link back to the full configuration. An optional
`&view=` suffix picks what the embed shows: the pipeline canvas (default),
the configuration (`&view=config`), or both stacked — canvas on top,
configuration below (`&view=both`). `&theme=light` or `&theme=dark` pins the
embed's theme (default: the reader's device preference), and the bar offers
a copy-config button. The Share dialog computes the iframe height to fit
this exact configuration — embeds are immutable snapshots, so the computed
height stays correct:

```html
<iframe
  src="https://otelflow.sluicio.com/#embed=1.rVNNb9swDP0rhLfTkNlxsq2dbju..."
  width="100%"
  height="480"
  style="border: 1px solid #e5e7eb; border-radius: 12px"
  loading="lazy"
  title="OTelFlow — OpenTelemetry Collector pipeline"
></iframe>
```

**Editing embeds** (`#edit=`, same payload, `&theme=` as above) let an app change a configuration it owns in the full editor: the canvas, component and pipeline dialogs, and the YAML with live diagnostics. The collector version is the payload's and cannot be changed, the distribution is contrib, there is no share, sample or clear, and nothing is kept in the browser's storage. The editor posts to its parent window, and only to a parent on its own origin (serve OTelFlow under a path of your app with `OTELFLOW_PREFIX`, see [Deployment](#deployment)), since the text can hold secrets the user typed: `{type: "otelflow:ready", version}` once the configuration is loaded, then `{type: "otelflow:change", yaml, valid, validating, errors, warnings}` about 300 ms after each edit and after each validation result, with the full text. `validating` is true while that text is still being checked (`valid`, `errors` and `warnings` are then those of the previous text). Edits through the canvas keep every value they do not change as written, including its quoting and comments, so a masked secret such as `"********"` comes back exactly as it went in. Check that an OTelFlow has this mode with `"edit"` in the `features` of `GET /api/meta`.

Because the format is stable and documented, links can also be generated
programmatically — for example from a repository's collector config in CI,
so a docs page always links to the current pipeline:

```js
// examples/make-share-link.mjs
import { readFileSync } from 'node:fs'
import { deflateRawSync } from 'node:zlib'

const yaml = readFileSync('otelcol.yaml', 'utf8')
const payload = deflateRawSync(
  Buffer.from(JSON.stringify({ v: '0.127.0', c: yaml })),
).toString('base64url')

console.log(`https://otelflow.sluicio.com/#share=1.${payload}`)
```

Run it directly: `node examples/make-share-link.mjs my-config.yaml 0.127.0`.
Point the base URL at your own instance to keep everything on your premises.

## For AI assistants (MCP + CLI)

AI models write collector configurations from stale training data — the
component renames of v0.146.0–v0.157.0 (e.g. `filestats` → `file_stats`)
happened after most cutoffs. OTelFlow gives agents current ground truth and a
verification loop: diagnostics carry the fix ("renamed to `file_stats` in
v0.152.0"), so generate → validate → apply hints converges immediately.

The `otelflow` CLI bundles everything (registry, validator, share links) in
one offline binary:

```sh
go install github.com/sluicio/otelflow/cmd/otelflow@latest

otelflow validate config.yaml            # exit 1 + hints when invalid
otelflow components -query kafka -kind receiver
otelflow share config.yaml               # link that opens the visual editor
```

`otelflow mcp` runs it as a Model Context Protocol server over stdio — a
local child process of the AI client, no network, no auth, configurations
never leave the machine. Tools: `validate_config`, `search_components`,
`get_component_schema`, `list_versions`, `make_share_link`.

```sh
claude mcp add otelflow -- otelflow mcp        # Claude Code
```

```json
{ "mcpServers": { "otelflow": { "command": "otelflow", "args": ["mcp"] } } }
```

(Claude Desktop, Cursor and other MCP clients use the JSON form.)

## VS Code extension

The [vscode/](vscode/) directory contains a VS Code extension that runs the
same WASM validation engine inside the editor: open a collector configuration
and version-aware diagnostics appear in the Problems panel, with the collector
version and distribution pickable from the status bar. The designer panel
renders the same flow canvas as the web app beside the editor, live as you
type — including the click-to-configure catalog and dialogs, which write
comment-preserving YAML back into the text document as normal editor edits.
The extension also registers the OTelFlow MCP server with VS Code, so the
editor's AI features get the same tools without any setup. Fully offline,
like everything else here. Install it as
[`sluicio.otelflow`](https://marketplace.visualstudio.com/items?itemName=sluicio.otelflow)
from the Marketplace, or grab the `.vsix` CI attaches to every run. See
[vscode/README.md](vscode/README.md).

## Development

Requires Go 1.24+ and Node 22+. One terminal:

```sh
cd web && npm install && npm run dev   # builds the WASM validator, serves on :5173
```

`go run ./cmd/server` is only needed when working on the REST API.

## Production build

```sh
cd web && npm run build     # emits web/dist
go run ./cmd/server         # serves API + web/dist on :7317
```

## Deployment

CI publishes a multi-arch image to `ghcr.io/sluicio/otelflow:latest` on every
push to main. The container is stateless — user configs live in the browser.

```sh
docker compose up -d                  # app on http://localhost:7317
docker compose --profile proxy up -d  # + Caddy on :80/:443 with automatic TLS
                                      #   (set your domain in deploy/Caddyfile)
```

Image tags: `:stable` moves only on tagged releases (what the compose file
uses — safe to auto-update), `:latest` follows every push to main, and
`:X.Y.Z` pins a release. To keep a self-hosted instance current without
manual deploys, pull on a schedule — `docker compose up -d` only replaces the
container when the image actually changed:

```sh
0 6 * * * cd /opt/otelflow && docker compose pull -q && docker compose up -d && docker image prune -f
```

The server honors the `PORT` environment variable, so the same image runs
unmodified on container platforms like Scaleway Serverless Containers or
Cloud Run. `-addr` and `-static` flags override the defaults.

To serve OTelFlow under a path of another site rather than at the root of
its own host, set `OTELFLOW_PREFIX` (or `-prefix`), for example
`OTELFLOW_PREFIX=/otelflow`, and route that path to the container without
rewriting it. Everything then lives under `/otelflow/`, including the API
and embeds (`https://example.com/otelflow/#embed=...`); the bare prefix
redirects to it. The frontend's asset URLs are relative, so a proxy that
strips the prefix instead works too, with no setting at all.

Optional: set `PLAUSIBLE_SCRIPT_URL` to your Plausible script URL to enable
cookieless page-view analytics on your instance (e.g.
`-e PLAUSIBLE_SCRIPT_URL=https://plausible.example.com/js/script.js`).
Without it, the app serves no analytics of any kind.

## Notes

- The component registry is two files merged at load time:
  `internal/registry/data/generated.json` is derived from the collector
  repositories by `cmd/registry-gen` (component presence per version,
  signals, stability, core/contrib membership) and
  `internal/registry/data/components.json` is the hand-curated overlay
  contributing config schemas, descriptions and deprecation guidance for
  the popular components. Regenerate with
  `GITHUB_TOKEN=$(gh auth token) go run ./cmd/registry-gen`.
- Custom/vendor components not in the registry are flagged as unknown but
  the rest of the config still validates.
- Styling follows the Sluicio design guidelines (v2 — sluice azure): the two
  theme token blocks in `web/src/styles.css` are copied from the guidelines
  and are the only place literal colors live. Light is the default theme;
  dark is applied via `data-theme="dark"` on `<html>` (per-device setting,
  auto follows the OS).

## License

Apache-2.0 — see [LICENSE](LICENSE). Third-party dependency licenses are
listed in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
