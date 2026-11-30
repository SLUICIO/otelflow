package validate

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/sluicio/otelflow/internal/registry"
)

// Component rules are the checks a collector makes in a component's
// Validate() that a field schema cannot express: one field against
// another, or against a default the user left in place. Each one mirrors
// the collector's own check, error for error, in the versions that have it
// (verified against the collector source and otelcol-contrib images).
//
// A rule only reports what is certain: a value it cannot read (an
// ${env:...} reference, a mistyped field the schema already reports) makes
// it say nothing.

// componentRules maps "kind:type" (the type's current name; a renamed type
// is checked under its new name in every version) to its rules.
var componentRules = map[string][]func(c *ruleCtx){
	"processor:batch":                 {batchRules},
	"processor:memory_limiter":        {memoryLimiterRules},
	"extension:memory_limiter":        {memoryLimiterRules},
	"processor:probabilistic_sampler": {probabilisticSamplerRules},
	"processor:tail_sampling":         {tailSamplingRules},
	"receiver:otlp":                   {otlpReceiverRules},
	"exporter:otlp_http":              {otlpHTTPExporterRules},
	"exporter:load_balancing":         {loadBalancingRules},
}

// retryDefaults are configretry.NewDefaultBackOffConfig, which these
// exporters use unchanged. Other exporters may set their own, so for them
// the retry rule compares only values that are written out.
var retryDefaults = map[string]bool{
	"exporter:otlp_grpc": true,
	"exporter:otlp_http": true,
	"exporter:kafka":     true,
}

func (v *validator) checkComponentRules(kind registry.Kind, comp *registry.Component, key, node *yaml.Node, path string) {
	typ := comp.Type
	if comp.RenamedTo != "" {
		typ = comp.RenamedTo
	}
	rulesKey := string(kind) + ":" + typ
	c := &ruleCtx{v: v, node: resolve(node), path: path, at: key}
	if c.node != nil && c.node.Kind != yaml.MappingNode && c.node.Tag != "!!null" {
		return // the schema check reports the shape
	}
	for _, rule := range componentRules[rulesKey] {
		rule(c)
	}
	if kind == registry.KindExporter {
		if retry, ok := c.sub("retry_on_failure"); ok {
			retryRules(retry, retryDefaults[rulesKey])
		}
		if queue, ok := c.sub("sending_queue"); ok {
			sendingQueueRules(queue)
		}
	}
}

// ruleCtx is one component config block (or a block nested in one).
type ruleCtx struct {
	v    *validator
	node *yaml.Node // mapping, or nil/null for an empty block
	path string
	at   *yaml.Node // where an error about the whole block points
}

func (c *ruleCtx) since(version string) bool {
	return registry.CompareVersions(c.v.version, version) >= 0
}

// entry returns the key and value nodes of a field, or nils.
func (c *ruleCtx) entry(name string) (key, val *yaml.Node) {
	if c.node == nil || c.node.Kind != yaml.MappingNode {
		return nil, nil
	}
	for i := 0; i+1 < len(c.node.Content); i += 2 {
		if k := resolve(c.node.Content[i]); k.Value == name {
			return k, resolve(c.node.Content[i+1])
		}
	}
	return nil, nil
}

func (c *ruleCtx) has(name string) bool {
	k, _ := c.entry(name)
	return k != nil
}

// scalar returns a field's literal value. ok is false when the field is
// set to something a rule cannot read: not a scalar, or a reference
// resolved only when the collector starts.
func (c *ruleCtx) scalar(name string) (s string, set, ok bool) {
	k, val := c.entry(name)
	if k == nil {
		return "", false, true
	}
	if val == nil || val.Tag == "!!null" {
		return "", true, true
	}
	if val.Kind != yaml.ScalarNode || strings.Contains(val.Value, "${") {
		return "", true, false
	}
	return val.Value, true, true
}

// number returns a numeric field, def when it is not set (or null).
func (c *ruleCtx) number(name string, def float64) (float64, bool) {
	s, _, ok := c.scalar(name)
	if !ok {
		return 0, false
	}
	if s == "" {
		return def, true
	}
	f, err := strconv.ParseFloat(s, 64)
	return f, err == nil
}

// duration returns a duration field, def when it is not set. The collector
// also takes a plain integer (nanoseconds); 0 is the common case.
func (c *ruleCtx) duration(name string, def time.Duration) (time.Duration, bool) {
	s, _, ok := c.scalar(name)
	if !ok {
		return 0, false
	}
	if s == "" {
		return def, true
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return time.Duration(n), true
	}
	d, err := time.ParseDuration(s)
	return d, err == nil
}

// durText shows a duration field as written, or d (its default) when it
// is left out.
func (c *ruleCtx) durText(name string, d time.Duration) string {
	if s, set, ok := c.scalar(name); set && ok && s != "" {
		return s
	}
	return fmtDuration(d)
}

// fmtDuration writes a duration the way a configuration would: 5m, not 5m0s.
func fmtDuration(d time.Duration) string {
	s := d.String()
	if strings.HasSuffix(s, "m0s") {
		s = strings.TrimSuffix(s, "0s")
	}
	if strings.HasSuffix(s, "h0m") {
		s = strings.TrimSuffix(s, "0m")
	}
	return s
}

// enabled reports whether an enabled field is anything but false.
func (c *ruleCtx) enabled() bool {
	s, _, ok := c.scalar("enabled")
	return !ok || s != "false"
}

// sub returns a nested block that is set to a mapping (or to null, which
// the collector treats as an empty block).
func (c *ruleCtx) sub(name string) (*ruleCtx, bool) {
	k, val := c.entry(name)
	if k == nil || (val != nil && val.Kind != yaml.MappingNode && val.Tag != "!!null") {
		return nil, false
	}
	return &ruleCtx{v: c.v, node: val, path: c.path + "." + name, at: k}, true
}

// errorAt reports an error on a field, or on the block when the field is
// left out (a default is the problem).
func (c *ruleCtx) errorAt(field, msg, hint string) {
	path, node := c.path, c.at
	if k, _ := c.entry(field); k != nil {
		path, node = c.path+"."+field, k
	}
	c.v.add(SevError, msg, path, node, hint)
}

func batchRules(c *ruleCtx) {
	size, ok1 := c.number("send_batch_size", 8192)
	max, ok2 := c.number("send_batch_max_size", 0)
	if ok1 && ok2 && max > 0 && max < size {
		msg := fmt.Sprintf("send_batch_max_size (%s) must be greater than or equal to send_batch_size (%s).", num(max), num(size))
		if !c.has("send_batch_size") {
			msg = fmt.Sprintf("send_batch_max_size (%s) must be greater than or equal to send_batch_size, which defaults to 8192.", num(max))
		}
		c.errorAt("send_batch_max_size", msg,
			"Raise send_batch_max_size to at least send_batch_size, or set send_batch_size lower. 0 means no maximum.")
	}
	if c.since("0.78.0") {
		duplicateKeys(c, "metadata_keys")
	}
}

// duplicateKeys reports a list entry that repeats another in any case.
func duplicateKeys(c *ruleCtx, field string) {
	_, list := c.entry(field)
	if list == nil || list.Kind != yaml.SequenceNode {
		return
	}
	seen := map[string]bool{}
	for _, it := range list.Content {
		it = resolve(it)
		if it.Kind != yaml.ScalarNode {
			continue
		}
		l := strings.ToLower(it.Value)
		if seen[l] {
			c.v.add(SevError, fmt.Sprintf("Duplicate entry '%s' in %s; entries are compared in any case.", it.Value, field),
				c.path+"."+field, it, "Remove the duplicate.")
			return
		}
		seen[l] = true
	}
}

func memoryLimiterRules(c *ruleCtx) {
	if d, ok := c.duration("check_interval", 0); ok && d <= 0 && c.has("check_interval") {
		// Left out, the schema reports it as required.
		c.errorAt("check_interval", "check_interval must be greater than zero.", "The collector checks memory use at this interval, e.g. 1s.")
	}

	limit, ok1 := c.number("limit_mib", 0)
	spike, ok2 := c.number("spike_limit_mib", 0)
	pct, ok3 := c.number("limit_percentage", 0)
	spikePct, ok4 := c.number("spike_limit_percentage", 0)
	if ok1 && ok3 && limit == 0 && pct == 0 {
		c.errorAt("limit_mib", "Set limit_mib or limit_percentage to a value greater than zero.",
			"limit_mib is a fixed limit in MiB; limit_percentage a share of the memory available.")
	}
	if ok3 && pct > 100 {
		c.errorAt("limit_percentage", "limit_percentage must not be greater than 100.", "")
	} else if ok4 && spikePct > 100 {
		c.errorAt("spike_limit_percentage", "spike_limit_percentage must not be greater than 100.", "")
	}
	if ok1 && ok2 && limit > 0 && spike >= limit {
		c.errorAt("spike_limit_mib", fmt.Sprintf("spike_limit_mib (%s) must be smaller than limit_mib (%s).", num(spike), num(limit)),
			"The spike limit is the headroom below limit_mib; around 20% of it is common.")
	}
	if ok3 && ok4 && pct > 0 && spikePct >= pct {
		c.errorAt("spike_limit_percentage", fmt.Sprintf("spike_limit_percentage (%s) must be smaller than limit_percentage (%s).", num(spikePct), num(pct)),
			"The spike limit is the headroom below limit_percentage.")
	}

	if !c.since("0.121.0") {
		return
	}
	minSoft, ok1 := c.duration("min_gc_interval_when_soft_limited", 10*time.Second)
	minHard, ok2 := c.duration("min_gc_interval_when_hard_limited", 0)
	if ok1 && ok2 && minSoft < minHard {
		c.errorAt(firstSet(c, "min_gc_interval_when_hard_limited", "min_gc_interval_when_soft_limited"),
			fmt.Sprintf("min_gc_interval_when_soft_limited (%s) must not be smaller than min_gc_interval_when_hard_limited (%s).", c.durText("min_gc_interval_when_soft_limited", minSoft), c.durText("min_gc_interval_when_hard_limited", minHard)),
			"min_gc_interval_when_soft_limited defaults to 10s.")
	}
	if !c.since("0.156.0") {
		return
	}
	maxSoft, ok3 := c.duration("max_gc_interval_when_soft_limited", 30*time.Second)
	maxHard, ok4 := c.duration("max_gc_interval_when_hard_limited", 30*time.Second)
	switch {
	case ok1 && ok3 && maxSoft > 0 && maxSoft < minSoft:
		c.errorAt(firstSet(c, "max_gc_interval_when_soft_limited", "min_gc_interval_when_soft_limited"),
			fmt.Sprintf("max_gc_interval_when_soft_limited (%s) must not be smaller than min_gc_interval_when_soft_limited (%s).", c.durText("max_gc_interval_when_soft_limited", maxSoft), c.durText("min_gc_interval_when_soft_limited", minSoft)),
			"max_gc_interval_when_soft_limited defaults to 30s; raise it, or set it to 0 to turn the maximum off.")
	case ok2 && ok4 && maxHard > 0 && maxHard < minHard:
		c.errorAt(firstSet(c, "max_gc_interval_when_hard_limited", "min_gc_interval_when_hard_limited"),
			fmt.Sprintf("max_gc_interval_when_hard_limited (%s) must not be smaller than min_gc_interval_when_hard_limited (%s).", c.durText("max_gc_interval_when_hard_limited", maxHard), c.durText("min_gc_interval_when_hard_limited", minHard)),
			"max_gc_interval_when_hard_limited defaults to 30s; raise it, or set it to 0 to turn the maximum off.")
	case ok3 && ok4 && maxSoft > 0 && maxHard > 0 && maxSoft < maxHard:
		c.errorAt(firstSet(c, "max_gc_interval_when_soft_limited", "max_gc_interval_when_hard_limited"),
			fmt.Sprintf("max_gc_interval_when_soft_limited (%s) must not be smaller than max_gc_interval_when_hard_limited (%s).", c.durText("max_gc_interval_when_soft_limited", maxSoft), c.durText("max_gc_interval_when_hard_limited", maxHard)),
			"Both default to 30s.")
	}
}

// firstSet returns the first of the fields that is written out, for
// pointing at the one the user changed.
func firstSet(c *ruleCtx, fields ...string) string {
	for _, f := range fields {
		if c.has(f) {
			return f
		}
	}
	return fields[0]
}

func probabilisticSamplerRules(c *ruleCtx) {
	if p, ok := c.number("sampling_percentage", 0); ok && p < 0 {
		c.errorAt("sampling_percentage", "sampling_percentage must not be negative.", "0 drops everything; 100 keeps everything.")
	}
	if !c.has("sampling_precision") {
		return
	}
	if p, ok := c.number("sampling_precision", 4); ok && (p < 1 || p > 14) {
		c.errorAt("sampling_precision", "sampling_precision must be between 1 and 14.", "It is the number of hex digits of the sampling threshold; the default is 4.")
	}
}

func tailSamplingRules(c *ruleCtx) {
	if !c.since("0.159.0") {
		return // no num_shards before; the field check reports it
	}
	if n, ok := c.number("num_shards", 0); ok && n > 256 {
		c.errorAt("num_shards", "num_shards must not be greater than 256.", "")
	}
}

func otlpReceiverRules(c *ruleCtx) {
	k, val := c.entry("protocols")
	if k == nil || (val != nil && val.Kind != yaml.MappingNode && val.Tag != "!!null") {
		return // the schema reports a missing or mistyped protocols
	}
	p := &ruleCtx{v: c.v, node: val, path: c.path + ".protocols"}
	if !p.has("grpc") && !p.has("http") {
		c.v.add(SevError, "The OTLP receiver needs at least one protocol.", c.path+".protocols", k,
			"Add grpc: (port 4317) or http: (port 4318) under protocols; an empty entry uses its defaults.")
	}
}

// otlpHTTPEndpoints are the endpoint fields an otlp_http exporter sets,
// by exporter ID, for the per-signal check in its pipelines.
type otlpHTTPEndpoints map[string]bool

func otlpHTTPExporterRules(c *ruleCtx) {
	set := otlpHTTPEndpoints{}
	for _, f := range []string{"endpoint", "traces_endpoint", "metrics_endpoint", "logs_endpoint", "profiles_endpoint"} {
		if s, has, ok := c.scalar(f); has && (s != "" || !ok) {
			set[f] = true
		}
	}
	if len(set) == 0 {
		c.v.add(SevError, "Missing required field 'endpoint'.", c.path, c.at,
			"Set endpoint, the base URL the signal paths are added to, or a per-signal traces_endpoint, metrics_endpoint or logs_endpoint.")
		return
	}
	c.v.otlpHTTP[strings.TrimPrefix(c.path, "exporters.")] = set
}

// checkOTLPHTTPSignal: an otlp_http exporter in a pipeline needs endpoint
// or that signal's own endpoint; the collector fails to build the
// pipeline otherwise.
func (v *validator) checkOTLPHTTPSignal(id, signal, pipelineID string, node *yaml.Node, path string) {
	set, ok := v.otlpHTTP[id]
	if !ok || set["endpoint"] || set[signal+"_endpoint"] {
		return
	}
	v.add(SevError,
		fmt.Sprintf("Exporter '%s' is used in pipeline '%s' but has neither endpoint nor %s_endpoint.", id, pipelineID, signal),
		path, node, fmt.Sprintf("Set %s_endpoint on '%s', or remove it from this pipeline.", signal, id))
}

func loadBalancingRules(c *ruleCtx) {
	if r, ok := c.sub("resolver"); ok && r.node != nil && r.node.Kind == yaml.MappingNode && len(r.node.Content) == 0 {
		c.errorAt("resolver", "The resolver needs one of static, dns, k8s or aws_cloud_map.", "static with a list of hostnames is the simplest.")
	}
	if !c.since("0.147.0") {
		return
	}
	key, _, ok := c.scalar("routing_key")
	if !ok {
		return
	}
	_, attrs := c.entry("routing_attributes")
	hasAttrs := attrs != nil && attrs.Kind == yaml.SequenceNode && len(attrs.Content) > 0
	switch {
	case key == "attributes" && !hasAttrs:
		c.errorAt("routing_key", "routing_key: attributes needs routing_attributes.", "List the attributes to route by under routing_attributes.")
	case key != "attributes" && hasAttrs:
		c.errorAt("routing_attributes", "routing_attributes is only used with routing_key: attributes.",
			"Remove routing_attributes, or set routing_key to attributes.")
	}
}

// retryRules: configretry.BackOffConfig. Before v0.156.0 the collector
// checks it only while retries are enabled. withDefaults compares against
// the default intervals; otherwise only written values are compared.
func retryRules(c *ruleCtx, withDefaults bool) {
	if !c.since("0.95.0") || (!c.since("0.156.0") && !c.enabled()) {
		return
	}
	if !withDefaults && !c.has("max_elapsed_time") {
		return
	}
	var initDef, maxDef, elapsedDef time.Duration = 5 * time.Second, 30 * time.Second, 5 * time.Minute
	if !withDefaults {
		initDef, maxDef = 0, 0
	}
	elapsed, ok := c.duration("max_elapsed_time", elapsedDef)
	if !ok || elapsed <= 0 {
		return
	}
	for _, f := range []struct {
		name string
		def  time.Duration
	}{{"max_interval", maxDef}, {"initial_interval", initDef}} {
		d, ok := c.duration(f.name, f.def)
		if !ok || d <= elapsed || (!withDefaults && !c.has(f.name)) {
			continue
		}
		msg := fmt.Sprintf("max_elapsed_time (%s) must not be less than %s (%s).", c.durText("max_elapsed_time", elapsed), f.name, c.durText(f.name, d))
		if !c.has("max_elapsed_time") {
			msg = fmt.Sprintf("%s (%s) must not be more than max_elapsed_time, which defaults to 5m.", f.name, c.durText(f.name, d))
		}
		c.errorAt(firstSet(c, "max_elapsed_time", f.name), msg,
			"Raise max_elapsed_time, the total time spent retrying (0 retries forever), or lower "+f.name+".")
		return
	}
}

// sendingQueueRules: exporterhelper's queue and its batch settings.
func sendingQueueRules(c *ruleCtx) {
	if c.enabled() {
		for _, f := range []string{"queue_size", "num_consumers"} {
			if n, ok := c.number(f, 1); ok && c.has(f) && n <= 0 {
				c.errorAt(f, f+" must be greater than zero.", "")
			}
		}
	}
	if s, set, ok := c.scalar("wait_for_result"); set && ok && s == "true" && c.has("storage") {
		c.errorAt("wait_for_result", "wait_for_result is not supported with a persistent queue (storage).",
			"Remove one of the two.")
	}
	batch, ok := c.sub("batch")
	if !ok || !c.since("0.146.0") {
		return
	}
	min, ok1 := batch.number("min_size", 8192)
	max, ok2 := batch.number("max_size", 0)
	if ok1 && ok2 && max > 0 && max < min {
		msg := fmt.Sprintf("max_size (%s) must be greater than or equal to min_size (%s).", num(max), num(min))
		if !batch.has("min_size") {
			msg = fmt.Sprintf("max_size (%s) must be greater than or equal to min_size, which defaults to 8192.", num(max))
		}
		batch.errorAt("max_size", msg, "Raise max_size to at least min_size, or set min_size lower. 0 means no maximum.")
	}
}

// num formats a number without a needless fraction.
func num(f float64) string {
	return strconv.FormatFloat(f, 'f', -1, 64)
}
