// Package validate performs semantic validation of OpenTelemetry Collector
// configurations against a version-aware component registry. It returns
// structured diagnostics with line/column positions taken from the YAML AST.
package validate

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/sluicio/otelflow/internal/registry"
)

type Severity string

const (
	SevError   Severity = "error"
	SevWarning Severity = "warning"
	SevInfo    Severity = "info"
)

// Fix is a machine-applicable remedy attached to a diagnostic — clients
// (the web problems panel, the VS Code quick fix, AI agents via MCP) can
// apply it without parsing the hint text.
type Fix struct {
	// Type of fix; currently only "rename".
	Type string `json:"type"`
	// Section the component lives in (receivers, exporters, …).
	Section string `json:"section"`
	// From and To are full component IDs (instance suffix preserved).
	From string `json:"from"`
	To   string `json:"to"`
}

type Diagnostic struct {
	Severity Severity `json:"severity"`
	Message  string   `json:"message"`
	Path     string   `json:"path,omitempty"`
	Line     int      `json:"line,omitempty"`
	Column   int      `json:"column,omitempty"`
	Hint     string   `json:"hint,omitempty"`
	Fix      *Fix     `json:"fix,omitempty"`
}

type Result struct {
	Valid       bool         `json:"valid"`
	Diagnostics []Diagnostic `json:"diagnostics"`
}

var sectionKinds = map[string]registry.Kind{
	"receivers":  registry.KindReceiver,
	"processors": registry.KindProcessor,
	"exporters":  registry.KindExporter,
	"extensions": registry.KindExtension,
	"connectors": registry.KindConnector,
}

var knownTopLevel = map[string]bool{
	"receivers": true, "processors": true, "exporters": true,
	"extensions": true, "connectors": true, "service": true,
}

// A component ID is type or type/name, parsed as the collector's
// component.ID does: around the first '/', each part trimmed of spaces, the
// type ASCII (a letter, then up to 62 letters, digits or '_'), the name 1 to
// 1024 bytes with no whitespace, control characters or symbols.
var (
	componentTypeRe = regexp.MustCompile(`^[a-zA-Z][0-9a-zA-Z_]{0,62}$`)
	componentNameRe = regexp.MustCompile(`^[^\pZ\pC\pS]+$`)
)

// componentIDError says what the collector would reject in id, or "".
func componentIDError(id string) string {
	typ, name, hasName := strings.Cut(id, "/")
	typ = strings.TrimSpace(typ)
	switch {
	case typ == "":
		return "the type before '/' is missing"
	case !componentTypeRe.MatchString(typ):
		return fmt.Sprintf("the type '%s' may only hold letters, digits and '_', starting with a letter", typ)
	case !hasName:
		return ""
	}
	name = strings.TrimSpace(name)
	switch {
	case name == "":
		return "the name after '/' is empty"
	case len(name) > 1024:
		return "the name is longer than 1024 bytes"
	case !componentNameRe.MatchString(name):
		return fmt.Sprintf("the name '%s' may not hold spaces, control characters or symbols such as + $ = < > | ~ ^ `", name)
	}
	return ""
}

// connectorsMinVersion is when connectors became a supported top-level
// section in the service config.
const connectorsMinVersion = "0.71.0"

type validator struct {
	reg       *registry.Registry
	version   string
	distro    string
	effective bool
	diags     []Diagnostic

	// defined[kind][fullID] -> key node, for reference checks and
	// unused-component warnings.
	defined map[registry.Kind]map[string]*yaml.Node
	used    map[registry.Kind]map[string]bool
	// invalid[kind][id]: defined under an ID the collector refuses. That
	// error is reported once, at the definition; references to the ID are
	// not also reported as undefined.
	invalid map[registry.Kind]map[string]bool

	// connector role usage: connectors must appear as exporter in one
	// pipeline and receiver in another.
	connAsExporter map[string]bool
	connAsReceiver map[string]bool
	connNodes      map[string]*yaml.Node

	// auth.authenticator references found in component configs, checked
	// against defined and enabled extensions once the service section is
	// known.
	authRefs []authRef

	// otlp_http exporters by ID, with the endpoints they set, checked
	// against the signals of the pipelines that use them.
	otlpHTTP map[string]otlpHTTPEndpoints
}

type authRef struct {
	id    string
	owner string // component path that references it
	node  *yaml.Node
}

// Options select what a configuration is checked against.
type Options struct {
	// Version is the collector version, e.g. "0.166.0".
	Version string
	// Distribution is "core" or "contrib"; "" skips distribution checks.
	Distribution string
	// Effective marks the configuration as one a running collector reported
	// about itself (its effective configuration over OpAMP, or
	// `otelcol print-config`), not one a person wrote. The collector builds
	// it by marshalling its typed configuration back out, which changes
	// what a check can conclude from it:
	//   - It leaves out fields it cannot marshal (host_metrics' scrapers),
	//     so a required field marked omittedFromEffective may be missing.
	//   - It writes every field it has, defaults included, so a field the
	//     schema does not know, or knows only for other versions, is a gap
	//     in the schema rather than a typo, and is not reported.
	//   - It writes an unset string as "", so an empty value passes an enum.
	// Everything else is checked as for a written configuration.
	Effective bool
}

// Validate checks a raw YAML collector config against the registry for the
// given collector version and distribution ("" skips distribution checks).
func Validate(reg *registry.Registry, configYAML, version, distro string) Result {
	return ValidateWith(reg, configYAML, Options{Version: version, Distribution: distro})
}

// ValidateWith checks a raw YAML collector config with the given options.
func ValidateWith(reg *registry.Registry, configYAML string, opts Options) Result {
	version := opts.Version
	v := &validator{
		reg:            reg,
		version:        version,
		distro:         opts.Distribution,
		effective:      opts.Effective,
		defined:        map[registry.Kind]map[string]*yaml.Node{},
		used:           map[registry.Kind]map[string]bool{},
		invalid:        map[registry.Kind]map[string]bool{},
		connAsExporter: map[string]bool{},
		connAsReceiver: map[string]bool{},
		connNodes:      map[string]*yaml.Node{},
		otlpHTTP:       map[string]otlpHTTPEndpoints{},
	}
	for _, k := range sectionKinds {
		v.defined[k] = map[string]*yaml.Node{}
		v.used[k] = map[string]bool{}
		v.invalid[k] = map[string]bool{}
	}

	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(configYAML), &doc); err != nil {
		v.addYAMLError(err)
		return v.result()
	}
	root := unwrapDoc(&doc)
	if root == nil || root.Kind == 0 || (root.Kind == yaml.ScalarNode && strings.TrimSpace(root.Value) == "") {
		v.add(SevInfo, "Configuration is empty — paste an OpenTelemetry Collector config to get started.", "", nil, "")
		return v.result()
	}
	if root.Kind != yaml.MappingNode {
		v.add(SevError, "The top level of a collector configuration must be a mapping.", "", root, "")
		return v.result()
	}

	var serviceNode *yaml.Node
	forEachEntry(root, func(key, val *yaml.Node) {
		name := key.Value
		switch {
		case name == "service":
			serviceNode = val
		case sectionKinds[name] != "":
			if name == "connectors" && registry.CompareVersions(version, connectorsMinVersion) < 0 {
				v.add(SevError,
					fmt.Sprintf("The 'connectors' section is not supported in collector v%s.", version),
					"connectors", key,
					fmt.Sprintf("Connectors were introduced in v%s. Select a newer collector version or remove the section.", connectorsMinVersion))
			}
			v.checkComponentSection(name, sectionKinds[name], val)
		default:
			if !knownTopLevel[name] {
				v.add(SevWarning, fmt.Sprintf("Unknown top-level section '%s'.", name), name, key,
					"Expected one of: receivers, processors, exporters, extensions, connectors, service.")
			}
		}
	})

	if serviceNode == nil {
		v.add(SevError, "Missing required 'service' section.", "", root,
			"Every collector config needs a service section with at least one pipeline.")
	} else {
		v.checkService(serviceNode)
	}

	v.checkUnused()
	v.checkConnectorRoles()
	v.checkAuthReferences()
	v.checkPlainSecrets(root)
	return v.result()
}

func (v *validator) checkComponentSection(section string, kind registry.Kind, node *yaml.Node) {
	node = resolve(node)
	if node == nil || node.Tag == "!!null" {
		return
	}
	if node.Kind != yaml.MappingNode {
		v.add(SevError, fmt.Sprintf("'%s' must be a mapping of component IDs to configurations.", section), section, node, "")
		return
	}
	forEachEntry(node, func(key, val *yaml.Node) {
		id := key.Value
		path := section + "." + id
		if reason := componentIDError(id); reason != "" {
			v.add(SevError, fmt.Sprintf("Invalid component ID '%s': %s.", id, reason), path, key,
				"Component IDs have the form 'type' or 'type/name', e.g. 'otlp' or 'otlp/internal'.")
			v.invalid[kind][id] = true
			return
		}
		if _, dup := v.defined[kind][id]; dup {
			v.add(SevError, fmt.Sprintf("Duplicate %s ID '%s'.", kind, id), path, key, "")
		}
		v.defined[kind][id] = key

		typeName := componentType(id)
		comp := v.reg.Find(kind, typeName)
		if comp == nil {
			hint := v.unknownTypeHint(kind, typeName)
			v.add(SevError, fmt.Sprintf("Unknown %s type '%s'.", kind, typeName), path, key, hint)
			return
		}
		if !comp.AvailableIn(v.version) {
			if comp.Removed != "" && registry.CompareVersions(v.version, comp.Removed) >= 0 {
				v.addWithFix(SevError,
					fmt.Sprintf("The %s '%s' was removed in v%s and does not exist in v%s.", kind, typeName, comp.Removed, v.version),
					path, key, removalHint(comp), renameFix(section, id, typeName, comp))
			} else {
				v.add(SevError,
					fmt.Sprintf("The %s '%s' is not available in v%s (added in v%s).", kind, typeName, v.version, comp.Added),
					path, key, fmt.Sprintf("Select collector version v%s or newer to use it.", comp.Added))
			}
			return
		}
		if !comp.InDistribution(v.distro) {
			v.add(SevError,
				fmt.Sprintf("The %s '%s' is not part of the %s distribution.", kind, typeName, v.distro),
				path, key,
				"It ships in the contrib distribution — switch the distribution selector, or use a collector build that includes it.")
		}
		if comp.AliasIn(v.version) {
			// The collector resolves the old name to the renamed component
			// and logs a deprecation warning, so this is not an error yet.
			v.addWithFix(SevWarning,
				fmt.Sprintf("The %s '%s' was renamed to '%s' in v%s; v%s still accepts the old name as a deprecated alias.",
					kind, typeName, comp.RenamedTo, comp.RenamedInVersion(), v.version),
				path, key, aliasHint(comp), renameFix(section, id, typeName, comp))
		} else if comp.DeprecatedIn(v.version) {
			v.addWithFix(SevWarning,
				fmt.Sprintf("The %s '%s' is deprecated since v%s.", kind, typeName, comp.Deprecated),
				path, key, removalHint(comp), renameFix(section, id, typeName, comp))
		}
		if schema := v.schemaFor(comp); len(schema) > 0 {
			v.checkAgainstSchema(schema, val, path)
		}
		v.checkComponentRules(kind, comp, key, val, path)
		if kind == registry.KindReceiver || kind == registry.KindExporter {
			v.collectAuthRefs(val, path)
		}
	})
}

// collectAuthRefs finds auth.authenticator references anywhere in a
// component config — they also appear nested, e.g. under a receiver's
// protocols.grpc block.
func (v *validator) collectAuthRefs(node *yaml.Node, owner string) {
	node = resolve(node)
	if node == nil {
		return
	}
	switch node.Kind {
	case yaml.MappingNode:
		forEachEntry(node, func(k, val *yaml.Node) {
			val = resolve(val)
			if k.Value == "auth" && val != nil && val.Kind == yaml.MappingNode {
				forEachEntry(val, func(ak, av *yaml.Node) {
					av = resolve(av)
					if ak.Value == "authenticator" && av != nil && av.Kind == yaml.ScalarNode && av.Value != "" {
						v.authRefs = append(v.authRefs, authRef{id: av.Value, owner: owner, node: av})
					}
				})
			}
			v.collectAuthRefs(val, owner)
		})
	case yaml.SequenceNode:
		for _, item := range node.Content {
			v.collectAuthRefs(item, owner)
		}
	}
}

// checkAuthReferences verifies every auth.authenticator points to a defined
// extension that is also enabled — the collector only starts extensions
// listed in service.extensions.
func (v *validator) checkAuthReferences() {
	for _, ref := range v.authRefs {
		if strings.Contains(ref.id, "${") {
			continue // expansion — opaque to us
		}
		if _, defined := v.defined[registry.KindExtension][ref.id]; !defined && !v.invalid[registry.KindExtension][ref.id] {
			v.add(SevError,
				fmt.Sprintf("The authenticator '%s' used by %s is not defined in the extensions section.", ref.id, ref.owner),
				ref.owner, ref.node,
				"Define an auth extension with this ID (e.g. basicauth, bearertokenauth, oauth2client) and enable it in service.extensions.")
			continue
		}
		if !v.used[registry.KindExtension][ref.id] {
			v.add(SevError,
				fmt.Sprintf("The authenticator '%s' used by %s is defined but not enabled.", ref.id, ref.owner),
				ref.owner, ref.node,
				fmt.Sprintf("Add '%s' to service.extensions — the collector only starts extensions listed there.", ref.id))
		}
	}
}

// schemaFor returns the schema to check a component's configuration
// against. A deprecated alias is the renamed component under its old name,
// so it takes the new name's configuration.
func (v *validator) schemaFor(comp *registry.Component) json.RawMessage {
	if comp.AliasIn(v.version) {
		if n := v.reg.Find(comp.Kind, comp.RenamedTo); n != nil && n.AvailableIn(v.version) && len(n.Schema) > 0 {
			return n.Schema
		}
	}
	return comp.Schema
}

// aliasHint tells how long a deprecated alias is accepted.
func aliasHint(c *registry.Component) string {
	if c.Removed != "" {
		return fmt.Sprintf("Rename it to '%s': v%s no longer accepts '%s'.", c.RenamedTo, c.Removed, c.Type)
	}
	return fmt.Sprintf("Rename it to '%s': a later collector release will stop accepting '%s'.", c.RenamedTo, c.Type)
}

// removalHint suggests the replacement for well-known deprecations.
func removalHint(c *registry.Component) string {
	if c.RenamedTo != "" {
		return fmt.Sprintf("It was renamed to '%s' in v%s — update the type name.", c.RenamedTo, c.RenamedInVersion())
	}
	switch {
	case c.Kind == registry.KindExporter && c.Type == "logging":
		return "Use the 'debug' exporter instead."
	case c.Kind == registry.KindExporter && c.Type == "jaeger":
		return "Jaeger accepts OTLP natively — use the 'otlp' exporter pointed at your Jaeger endpoint."
	case c.Kind == registry.KindExtension && c.Type == "memory_ballast":
		return "Use the GOMEMLIMIT environment variable instead."
	}
	if c.Removed != "" {
		return fmt.Sprintf("It was removed in v%s.", c.Removed)
	}
	return ""
}

func (v *validator) unknownTypeHint(kind registry.Kind, typeName string) string {
	// 'sluicio' is a designer preset, not a real collector component.
	if kind == registry.KindExporter && typeName == "sluicio" {
		return "Sluicio ingest speaks OTLP — use an 'otlphttp' exporter with an 'Authorization: Bearer <token>' header. The catalog's Sluicio preset configures this for you."
	}
	// Same type under a different kind is a common mistake.
	for _, k := range []registry.Kind{registry.KindReceiver, registry.KindProcessor, registry.KindExporter, registry.KindExtension, registry.KindConnector} {
		if k == kind {
			continue
		}
		if c := v.reg.Find(k, typeName); c != nil && c.AvailableIn(v.version) {
			return fmt.Sprintf("'%s' exists as a %s — is it in the wrong section?", typeName, k)
		}
	}
	// Otherwise suggest the closest known type of this kind.
	best, bestDist := "", 3
	for _, c := range v.reg.Components {
		if c.Kind != kind || !c.AvailableIn(v.version) || c.AliasIn(v.version) {
			continue
		}
		if d := levenshtein(typeName, c.Type); d < bestDist {
			best, bestDist = c.Type, d
		}
	}
	if best != "" {
		return fmt.Sprintf("Did you mean '%s'?", best)
	}
	return "This designer validates against a curated registry — custom or vendor components are flagged but may still be valid in your build."
}

// --- service section ---

// telemetrySchema models service::telemetry — the collector's own logs,
// metrics and traces — from the otelconftelemetry config structs at v0.158.0.
// Reader/processor entries are otelconf documents, kept free-form. The
// metrics and traces levels parse case-insensitively, and the collector
// reports them capitalised (level: Normal) in its effective configuration.
var telemetrySchema = json.RawMessage(`{
  "type": "object",
  "properties": {
    "logs": {
      "type": "object",
      "properties": {
        "level": {"type": "string", "enum": ["debug", "info", "warn", "error", "dpanic", "panic", "fatal"], "default": "info"},
        "development": {"type": "bool"},
        "encoding": {"type": "string", "enum": ["console", "json"], "default": "console"},
        "disable_caller": {"type": "bool"},
        "disable_stacktrace": {"type": "bool"},
        "sampling": {"type": "object", "properties": {
          "enabled": {"type": "bool", "default": true},
          "tick": {"type": "duration"},
          "initial": {"type": "int"},
          "thereafter": {"type": "int"}
        }},
        "output_paths": {"type": "array", "items": {"type": "string"}},
        "error_output_paths": {"type": "array", "items": {"type": "string"}},
        "initial_fields": {"type": "map"},
        "processors": {"type": "array", "items": {"type": "object"}, "description": "otelconf log record processors (e.g. batch with an otlp exporter)."},
        "disable_zap_resource": {"type": "bool"}
      }
    },
    "metrics": {
      "type": "object",
      "properties": {
        "level": {"type": "string", "enum": ["none", "basic", "normal", "detailed"], "caseInsensitive": true, "default": "normal"},
        "readers": {"type": "array", "items": {"type": "object"}, "description": "otelconf metric readers (pull prometheus or periodic otlp)."},
        "views": {"type": "array", "items": {"type": "object"}}
      }
    },
    "traces": {
      "type": "object",
      "properties": {
        "level": {"type": "string", "enum": ["none", "basic", "normal", "detailed"], "caseInsensitive": true},
        "propagators": {"type": "array", "items": {"type": "string"}},
        "processors": {"type": "array", "items": {"type": "object"}, "description": "otelconf span processors (e.g. batch with an otlp exporter)."},
        "sampler": {"type": "object"},
        "limits": {"type": "object"}
      }
    },
    "resource": {"type": "object", "description": "Resource attributes for the collector's own telemetry."}
  }
}`)

func (v *validator) checkService(node *yaml.Node) {
	node = resolve(node)
	if node == nil || node.Kind != yaml.MappingNode {
		v.add(SevError, "'service' must be a mapping.", "service", node, "")
		return
	}
	var pipelines *yaml.Node
	forEachEntry(node, func(key, val *yaml.Node) {
		switch key.Value {
		case "pipelines":
			pipelines = val
		case "extensions":
			v.checkServiceExtensions(val)
		case "telemetry":
			v.checkAgainstSchema(telemetrySchema, val, "service.telemetry")
		default:
			v.add(SevWarning, fmt.Sprintf("Unknown service field '%s'.", key.Value), "service."+key.Value, key,
				"Expected: pipelines, extensions, telemetry.")
		}
	})
	if pipelines == nil {
		v.add(SevError, "service has no 'pipelines' — the collector will not start.", "service", node,
			"Define at least one pipeline, e.g. service.pipelines.traces.")
		return
	}
	p := resolve(pipelines)
	if p == nil || p.Kind != yaml.MappingNode || len(p.Content) == 0 {
		v.add(SevError, "'service.pipelines' must contain at least one pipeline.", "service.pipelines", pipelines, "")
		return
	}
	forEachEntry(p, func(key, val *yaml.Node) {
		v.checkPipeline(key, val)
	})
}

func (v *validator) checkServiceExtensions(node *yaml.Node) {
	node = resolve(node)
	if node == nil || node.Tag == "!!null" {
		return
	}
	if node.Kind != yaml.SequenceNode {
		v.add(SevError, "'service.extensions' must be a list of extension IDs.", "service.extensions", node, "")
		return
	}
	for _, item := range node.Content {
		item = resolve(item)
		id := item.Value
		v.used[registry.KindExtension][id] = true
		if _, ok := v.defined[registry.KindExtension][id]; !ok && !v.invalid[registry.KindExtension][id] {
			v.add(SevError, fmt.Sprintf("Extension '%s' is enabled but not defined in the 'extensions' section.", id),
				"service.extensions", item, "")
		}
	}
}

func (v *validator) checkPipeline(key, val *yaml.Node) {
	id := key.Value
	signal := componentType(id) // pipeline IDs share the type[/name] form
	path := "service.pipelines." + id
	if signal != "traces" && signal != "metrics" && signal != "logs" {
		v.add(SevError, fmt.Sprintf("Unknown pipeline type '%s'.", signal), path, key,
			"Pipelines must be named traces, metrics or logs, optionally with a /suffix (e.g. traces/backend).")
		return
	}
	val = resolve(val)
	if val == nil || val.Kind != yaml.MappingNode {
		v.add(SevError, fmt.Sprintf("Pipeline '%s' must be a mapping with receivers and exporters.", id), path, key, "")
		return
	}
	var haveReceivers, haveExporters bool
	forEachEntry(val, func(k, list *yaml.Node) {
		switch k.Value {
		case "receivers":
			haveReceivers = v.checkPipelineRefs(id, signal, "receivers", list, path)
		case "processors":
			v.checkPipelineRefs(id, signal, "processors", list, path)
		case "exporters":
			haveExporters = v.checkPipelineRefs(id, signal, "exporters", list, path)
		default:
			v.add(SevWarning, fmt.Sprintf("Unknown pipeline field '%s'.", k.Value), path+"."+k.Value, k,
				"Pipelines accept: receivers, processors, exporters.")
		}
	})
	if !haveReceivers {
		v.add(SevError, fmt.Sprintf("Pipeline '%s' has no receivers.", id), path, key,
			"A pipeline needs at least one receiver (or connector) feeding it.")
	}
	if !haveExporters {
		v.add(SevError, fmt.Sprintf("Pipeline '%s' has no exporters.", id), path, key,
			"A pipeline needs at least one exporter (or connector) consuming it.")
	}
}

// checkPipelineRefs validates one of the receivers/processors/exporters lists
// of a pipeline. Returns true if the list contains at least one entry.
func (v *validator) checkPipelineRefs(pipelineID, signal, role string, list *yaml.Node, basePath string) bool {
	list = resolve(list)
	path := basePath + "." + role
	if list == nil || list.Tag == "!!null" {
		return false
	}
	if list.Kind != yaml.SequenceNode {
		v.add(SevError, fmt.Sprintf("'%s' of pipeline '%s' must be a list.", role, pipelineID), path, list, "")
		return false
	}
	for _, item := range list.Content {
		item = resolve(item)
		id := item.Value
		typeName := componentType(id)

		switch role {
		case "processors":
			v.used[registry.KindProcessor][id] = true
			if _, ok := v.defined[registry.KindProcessor][id]; !ok {
				if v.invalid[registry.KindProcessor][id] {
					continue
				}
				v.add(SevError, fmt.Sprintf("Processor '%s' is used in pipeline '%s' but not defined.", id, pipelineID), path, item, "")
				continue
			}
			v.checkSignalSupport(registry.KindProcessor, typeName, signal, pipelineID, item, path)
		case "receivers", "exporters":
			kind := registry.KindReceiver
			if role == "exporters" {
				kind = registry.KindExporter
			}
			if _, isConn := v.defined[registry.KindConnector][id]; isConn {
				v.used[registry.KindConnector][id] = true
				v.connNodes[id] = item
				if role == "exporters" {
					v.connAsExporter[id] = true
					v.checkConnectorSignal(id, typeName, signal, "from", pipelineID, item, path)
				} else {
					v.connAsReceiver[id] = true
					v.checkConnectorSignal(id, typeName, signal, "to", pipelineID, item, path)
				}
				continue
			}
			v.used[kind][id] = true
			if _, ok := v.defined[kind][id]; !ok {
				if v.invalid[kind][id] || v.invalid[registry.KindConnector][id] {
					continue
				}
				v.add(SevError, fmt.Sprintf("%s '%s' is used in pipeline '%s' but not defined.",
					capitalize(string(kind)), id, pipelineID), path, item,
					fmt.Sprintf("Add it under the top-level '%ss' section.", kind))
				continue
			}
			v.checkSignalSupport(kind, typeName, signal, pipelineID, item, path)
			if kind == registry.KindExporter {
				v.checkOTLPHTTPSignal(id, signal, pipelineID, item, path)
			}
		}
	}
	return len(list.Content) > 0
}

func (v *validator) checkSignalSupport(kind registry.Kind, typeName, signal, pipelineID string, node *yaml.Node, path string) {
	comp := v.reg.Find(kind, typeName)
	if comp == nil || !comp.AvailableIn(v.version) {
		return // definition site already reported it
	}
	for _, s := range comp.Signals {
		if s == signal {
			return
		}
	}
	v.add(SevError,
		fmt.Sprintf("The %s '%s' does not support %s and cannot be used in pipeline '%s'.", kind, typeName, signal, pipelineID),
		path, node,
		fmt.Sprintf("'%s' supports: %s.", typeName, strings.Join(comp.Signals, ", ")))
}

func (v *validator) checkConnectorSignal(id, typeName, signal, dir, pipelineID string, node *yaml.Node, path string) {
	comp := v.reg.Find(registry.KindConnector, typeName)
	if comp == nil || !comp.AvailableIn(v.version) {
		return
	}
	for _, c := range comp.Connects {
		if (dir == "from" && c.From == signal) || (dir == "to" && c.To == signal) {
			return
		}
	}
	role, prep := "consume from", "as an exporter of"
	if dir == "to" {
		role, prep = "emit into", "as a receiver of"
	}
	pairs := make([]string, 0, len(comp.Connects))
	for _, c := range comp.Connects {
		pairs = append(pairs, c.From+" → "+c.To)
	}
	v.add(SevError,
		fmt.Sprintf("Connector '%s' cannot %s a %s pipeline (%s pipeline '%s').", id, role, signal, prep, pipelineID),
		path, node,
		fmt.Sprintf("'%s' supports: %s.", typeName, strings.Join(pairs, ", ")))
}

func (v *validator) checkUnused() {
	type kn struct {
		kind registry.Kind
		id   string
		node *yaml.Node
	}
	var unused []kn
	for kind, defs := range v.defined {
		if kind == registry.KindConnector {
			continue // connectors get their own role check
		}
		for id, node := range defs {
			if !v.used[kind][id] {
				unused = append(unused, kn{kind, id, node})
			}
		}
	}
	sort.Slice(unused, func(i, j int) bool { return unused[i].node.Line < unused[j].node.Line })
	for _, u := range unused {
		msg := fmt.Sprintf("%s '%s' is defined but not used in any pipeline.", capitalize(string(u.kind)), u.id)
		hint := "Add it to a pipeline in service.pipelines, or remove it."
		if u.kind == registry.KindExtension {
			msg = fmt.Sprintf("Extension '%s' is defined but not enabled.", u.id)
			hint = "Add it to service.extensions, or remove it."
		}
		v.add(SevWarning, msg, string(u.kind)+"s."+u.id, u.node, hint)
	}
}

func (v *validator) checkConnectorRoles() {
	for id, node := range v.defined[registry.KindConnector] {
		asExp, asRecv := v.connAsExporter[id], v.connAsReceiver[id]
		switch {
		case !asExp && !asRecv:
			v.add(SevWarning, fmt.Sprintf("Connector '%s' is defined but not used in any pipeline.", id),
				"connectors."+id, node,
				"A connector must be listed as an exporter in one pipeline and a receiver in another.")
		case asExp && !asRecv:
			v.add(SevError, fmt.Sprintf("Connector '%s' is used as an exporter but never as a receiver.", id),
				"connectors."+id, node,
				"Add it to the receivers list of the pipeline that should consume its output.")
		case asRecv && !asExp:
			v.add(SevError, fmt.Sprintf("Connector '%s' is used as a receiver but never as an exporter.", id),
				"connectors."+id, node,
				"Add it to the exporters list of the pipeline that should feed it.")
		}
	}
}

// --- schema checking ---

type schema struct {
	Type                 string             `json:"type"`
	Properties           map[string]*schema `json:"properties"`
	Items                *schema            `json:"items"`
	Values               *schema            `json:"values"`
	Enum                 []string           `json:"enum"`
	Required             []string           `json:"required"`
	AdditionalProperties bool               `json:"additionalProperties"`
	Description          string             `json:"description"`

	// Added and Removed bound the collector versions a field exists in, the
	// way a component's added/removed do: outside them the collector
	// rejects the field. On an anyOf alternative they bound the versions
	// that accept that form.
	Added   string `json:"added"`
	Removed string `json:"removed"`
	// AnyOf lists other shapes the collector also accepts for this field,
	// e.g. headers as a list of name/value pairs besides a map. A value is
	// checked against the first alternative of its shape (mapping, list or
	// scalar) when the main schema's shape does not fit it.
	AnyOf []*schema `json:"anyOf"`
	// CaseInsensitive enums match in any case (level: Normal).
	CaseInsensitive bool `json:"caseInsensitive"`
	// MaxProperties caps the entries of an object; 0 means it must be {}.
	MaxProperties *int `json:"maxProperties"`
	// OmittedFromEffective marks a field the collector leaves out when it
	// reports its effective configuration, so a required one is not
	// required there (see Options.Effective).
	OmittedFromEffective bool `json:"omittedFromEffective"`
}

// availableIn reports whether the field (or alternative) exists in version.
func (s *schema) availableIn(version string) bool {
	if s.Added != "" && registry.CompareVersions(version, s.Added) < 0 {
		return false
	}
	if s.Removed != "" && registry.CompareVersions(version, s.Removed) >= 0 {
		return false
	}
	return true
}

// shapeFits reports whether a YAML node has the shape a schema type needs:
// a mapping for object and map, a list for array, a scalar otherwise.
func shapeFits(typ string, node *yaml.Node) bool {
	switch typ {
	case "":
		return true
	case "object", "map":
		return node.Kind == yaml.MappingNode
	case "array":
		return node.Kind == yaml.SequenceNode
	default:
		return node.Kind == yaml.ScalarNode
	}
}

var durationRe = regexp.MustCompile(`^\d+(\.\d+)?(ns|us|µs|ms|s|m|h)(\d+(\.\d+)?(ns|us|µs|ms|s|m|h))*$`)

func (v *validator) checkAgainstSchema(raw json.RawMessage, node *yaml.Node, path string) {
	var s schema
	if err := json.Unmarshal(raw, &s); err != nil {
		return
	}
	v.checkSchemaNode(&s, node, path)
}

func (v *validator) checkSchemaNode(s *schema, node *yaml.Node, path string) {
	node = resolve(node)
	isNull := node == nil || node.Tag == "!!null"

	// Required fields apply even when the config block is empty.
	if s.Type == "object" && len(s.Required) > 0 {
		present := map[string]bool{}
		if !isNull && node.Kind == yaml.MappingNode {
			forEachEntry(node, func(k, _ *yaml.Node) { present[k.Value] = true })
		}
		for _, req := range s.Required {
			if present[req] {
				continue
			}
			if p := s.Properties[req]; p != nil && (!p.availableIn(v.version) || (v.effective && p.OmittedFromEffective)) {
				continue
			}
			v.add(SevError, fmt.Sprintf("Missing required field '%s'.", req), path, node, "")
		}
	}
	if isNull {
		return
	}

	// Values containing env-var/config expansion are opaque to us.
	if node.Kind == yaml.ScalarNode && strings.Contains(node.Value, "${") {
		return
	}

	// A value in another shape the collector also accepts is checked
	// against that alternative instead.
	var shapeHint string
	if !shapeFits(s.Type, node) {
		for _, alt := range s.AnyOf {
			if !shapeFits(alt.Type, node) {
				continue
			}
			if alt.availableIn(v.version) {
				v.checkSchemaNode(alt, node, path)
				return
			}
			if alt.Added != "" && registry.CompareVersions(v.version, alt.Added) < 0 {
				shapeHint = fmt.Sprintf("Collector v%s and newer also accept it as %s.", alt.Added, shapeName(alt.Type))
			}
		}
	}

	switch s.Type {
	case "object":
		if node.Kind != yaml.MappingNode {
			v.add(SevError, fmt.Sprintf("'%s' must be a mapping.", lastSegment(path)), path, node, shapeHint)
			return
		}
		if s.MaxProperties != nil && len(node.Content)/2 > *s.MaxProperties {
			msg := fmt.Sprintf("'%s' accepts at most %d fields.", lastSegment(path), *s.MaxProperties)
			if *s.MaxProperties == 0 {
				msg = fmt.Sprintf("'%s' must be empty ({}) when written as a mapping.", lastSegment(path))
			}
			v.add(SevError, msg, path, node, "")
			return
		}
		forEachEntry(node, func(k, val *yaml.Node) {
			sub, known := s.Properties[k.Value]
			if known && !sub.availableIn(v.version) && !v.effective {
				v.add(SevError, fieldVersionMessage(k.Value, sub, v.version), path+"."+k.Value, k, sub.Description)
				return
			}
			if !known {
				if !s.AdditionalProperties && len(s.Properties) > 0 && !v.effective {
					v.add(SevWarning, fmt.Sprintf("Unrecognized field '%s'.", k.Value), path+"."+k.Value, k,
						knownFieldsHint(s))
				}
				return
			}
			v.checkSchemaNode(sub, val, path+"."+k.Value)
		})
	case "map":
		if node.Kind != yaml.MappingNode {
			v.add(SevError, fmt.Sprintf("'%s' must be a mapping.", lastSegment(path)), path, node, shapeHint)
			return
		}
		if s.Values != nil {
			forEachEntry(node, func(k, val *yaml.Node) {
				v.checkSchemaNode(s.Values, val, path+"."+k.Value)
			})
		}
	case "array":
		if node.Kind != yaml.SequenceNode {
			v.add(SevError, fmt.Sprintf("'%s' must be a list.", lastSegment(path)), path, node, shapeHint)
			return
		}
		if s.Items != nil {
			for i, item := range node.Content {
				v.checkSchemaNode(s.Items, item, fmt.Sprintf("%s[%d]", path, i))
			}
		}
	case "string":
		if node.Kind != yaml.ScalarNode {
			v.add(SevError, fmt.Sprintf("'%s' must be a string.", lastSegment(path)), path, node, shapeHint)
			return
		}
		if v.effective && node.Value == "" {
			return // an unset field, marshalled as its zero value
		}
		if len(s.Enum) > 0 && !enumContains(s.Enum, node.Value, s.CaseInsensitive) {
			v.add(SevError, fmt.Sprintf("'%s' must be one of: %s.", lastSegment(path), strings.Join(s.Enum, ", ")), path, node, "")
		}
	case "int", "number":
		if node.Kind != yaml.ScalarNode || (node.Tag != "!!int" && node.Tag != "!!float") {
			v.add(SevError, fmt.Sprintf("'%s' must be a number.", lastSegment(path)), path, node, "")
		} else if s.Type == "int" && node.Tag == "!!float" {
			v.add(SevError, fmt.Sprintf("'%s' must be an integer.", lastSegment(path)), path, node, "")
		}
	case "bool":
		if node.Kind != yaml.ScalarNode || node.Tag != "!!bool" {
			v.add(SevError, fmt.Sprintf("'%s' must be true or false.", lastSegment(path)), path, node, "")
		}
	case "duration":
		ok := node.Kind == yaml.ScalarNode &&
			(node.Tag == "!!int" || durationRe.MatchString(strings.TrimSpace(node.Value)))
		if !ok {
			v.add(SevError, fmt.Sprintf("'%s' must be a duration like 200ms, 10s or 1m.", lastSegment(path)), path, node, "")
		}
	}
}

// fieldVersionMessage explains a known field used outside the versions it
// exists in.
func fieldVersionMessage(name string, s *schema, version string) string {
	if s.Removed != "" && registry.CompareVersions(version, s.Removed) >= 0 {
		return fmt.Sprintf("Field '%s' was removed in v%s and does not exist in v%s.", name, s.Removed, version)
	}
	return fmt.Sprintf("Field '%s' is not available in v%s (added in v%s).", name, version, s.Added)
}

func shapeName(typ string) string {
	switch typ {
	case "object", "map":
		return "a mapping"
	case "array":
		return "a list"
	}
	return "a single value"
}

func enumContains(enum []string, s string, caseInsensitive bool) bool {
	for _, e := range enum {
		if e == s || (caseInsensitive && strings.EqualFold(e, s)) {
			return true
		}
	}
	return false
}

func knownFieldsHint(s *schema) string {
	if len(s.Properties) == 0 {
		return ""
	}
	keys := make([]string, 0, len(s.Properties))
	for k := range s.Properties {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if len(keys) > 8 {
		keys = append(keys[:8], "…")
	}
	return "Known fields: " + strings.Join(keys, ", ") + "."
}

// --- helpers ---

func (v *validator) result() Result {
	valid := true
	for _, d := range v.diags {
		if d.Severity == SevError {
			valid = false
			break
		}
	}
	if v.diags == nil {
		v.diags = []Diagnostic{}
	}
	sort.SliceStable(v.diags, func(i, j int) bool { return v.diags[i].Line < v.diags[j].Line })
	return Result{Valid: valid, Diagnostics: v.diags}
}

func (v *validator) add(sev Severity, msg, path string, node *yaml.Node, hint string) {
	v.addWithFix(sev, msg, path, node, hint, nil)
}

func (v *validator) addWithFix(sev Severity, msg, path string, node *yaml.Node, hint string, fix *Fix) {
	d := Diagnostic{Severity: sev, Message: msg, Path: path, Hint: hint, Fix: fix}
	if node != nil {
		d.Line, d.Column = node.Line, node.Column
	}
	v.diags = append(v.diags, d)
}

// renameFix builds the fix for a component whose type was renamed upstream,
// preserving any instance suffix (filestats/disk → file_stats/disk).
func renameFix(section, id, typeName string, comp *registry.Component) *Fix {
	if comp.RenamedTo == "" {
		return nil
	}
	return &Fix{Type: "rename", Section: section, From: id, To: comp.RenamedTo + strings.TrimPrefix(id, typeName)}
}

var yamlErrLineRe = regexp.MustCompile(`(?:yaml: )?line (\d+):`)

func (v *validator) addYAMLError(err error) {
	msg := err.Error()
	line := 0
	if m := yamlErrLineRe.FindStringSubmatch(msg); m != nil {
		fmt.Sscanf(m[1], "%d", &line)
	}
	msg = strings.TrimPrefix(msg, "yaml: ")
	v.diags = append(v.diags, Diagnostic{
		Severity: SevError,
		Message:  "YAML syntax error: " + msg,
		Line:     line,
	})
}

func unwrapDoc(n *yaml.Node) *yaml.Node {
	if n.Kind == yaml.DocumentNode && len(n.Content) > 0 {
		return resolve(n.Content[0])
	}
	return resolve(n)
}

func resolve(n *yaml.Node) *yaml.Node {
	for n != nil && n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	return n
}

func forEachEntry(mapping *yaml.Node, fn func(key, val *yaml.Node)) {
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		fn(resolve(mapping.Content[i]), mapping.Content[i+1])
	}
}

// componentType returns the type part of a 'type/name' component ID.
func componentType(id string) string {
	if i := strings.IndexByte(id, '/'); i >= 0 {
		return id[:i]
	}
	return id
}

func lastSegment(path string) string {
	if i := strings.LastIndexByte(path, '.'); i >= 0 {
		return path[i+1:]
	}
	return path
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func levenshtein(a, b string) int {
	la, lb := len(a), len(b)
	if la == 0 {
		return lb
	}
	if lb == 0 {
		return la
	}
	prev := make([]int, lb+1)
	cur := make([]int, lb+1)
	for j := 0; j <= lb; j++ {
		prev[j] = j
	}
	for i := 1; i <= la; i++ {
		cur[0] = i
		for j := 1; j <= lb; j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min3(cur[j-1]+1, prev[j]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[lb]
}

func min3(a, b, c int) int {
	if b < a {
		a = b
	}
	if c < a {
		a = c
	}
	return a
}
