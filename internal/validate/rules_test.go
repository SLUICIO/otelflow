package validate

import (
	"strings"
	"testing"
)

// ruleConfig puts one component block into a configuration whose other
// parts are valid, so only the block's own diagnostics remain.
func ruleConfig(section, id, block string) string {
	receiver, processor, exporter := "otlp", "transform", "debug"
	parts := map[string]string{
		"receivers":  "  otlp:\n    protocols:\n      grpc:\n",
		"processors": "  transform:\n",
		"exporters":  "  debug:\n",
	}
	parts[section] = "  " + id + ":\n" + block
	switch section {
	case "receivers":
		receiver = id
	case "processors":
		processor = id
	case "exporters":
		exporter = id
	}
	return "receivers:\n" + parts["receivers"] +
		"processors:\n" + parts["processors"] +
		"exporters:\n" + parts["exporters"] +
		"service:\n  pipelines:\n    traces:\n" +
		"      receivers: [" + receiver + "]\n" +
		"      processors: [" + processor + "]\n" +
		"      exporters: [" + exporter + "]\n"
}

// Each case is a check the collector makes in a component's Validate().
// want is a part of the expected error, "" when the collector accepts the
// block. Every case was checked with otelcol-contrib validate, 0.166.0 and
// (for the old names and versions) 0.146.0.
func TestComponentRules(t *testing.T) {

	reg := mustRegistry(t)
	cases := []struct {
		name, version, section, id, block, want string
	}{
		// batch
		{"batch max below the default size", "0.166.0", "processors", "batch",
			"    send_batch_max_size: 128\n", "send_batch_max_size (128) must be greater than or equal to send_batch_size, which defaults to 8192."},
		{"batch max below the size", "0.166.0", "processors", "batch",
			"    send_batch_size: 200\n    send_batch_max_size: 100\n", "send_batch_max_size (100) must be greater than or equal to send_batch_size (200)."},
		{"batch max at least the size", "0.166.0", "processors", "batch",
			"    send_batch_size: 100\n    send_batch_max_size: 128\n", ""},
		{"batch max 0 is no maximum", "0.166.0", "processors", "batch",
			"    send_batch_max_size: 0\n", ""},
		{"batch sizes from the environment", "0.166.0", "processors", "batch",
			"    send_batch_max_size: ${env:MAX}\n", ""},
		{"batch duplicate metadata keys", "0.166.0", "processors", "batch",
			"    metadata_keys: [Tenant, tenant]\n", "Duplicate entry 'tenant' in metadata_keys"},

		// memory_limiter
		{"memory_limiter check_interval 0", "0.166.0", "processors", "memory_limiter",
			"    check_interval: 0s\n    limit_mib: 100\n", "check_interval must be greater than zero."},
		{"memory_limiter without a limit", "0.166.0", "processors", "memory_limiter",
			"    check_interval: 1s\n", "Set limit_mib or limit_percentage"},
		{"memory_limiter spike_limit_mib not below limit_mib", "0.166.0", "processors", "memory_limiter",
			"    check_interval: 1s\n    limit_mib: 100\n    spike_limit_mib: 100\n", "spike_limit_mib (100) must be smaller than limit_mib (100)."},
		{"memory_limiter spike_limit_percentage not below limit_percentage", "0.166.0", "processors", "memory_limiter",
			"    check_interval: 1s\n    limit_percentage: 50\n    spike_limit_percentage: 60\n", "spike_limit_percentage (60) must be smaller than limit_percentage (50)."},
		{"memory_limiter limit_percentage over 100", "0.166.0", "processors", "memory_limiter",
			"    check_interval: 1s\n    limit_percentage: 120\n", "limit_percentage must not be greater than 100."},
		{"memory_limiter spike below limit", "0.166.0", "processors", "memory_limiter",
			"    check_interval: 1s\n    limit_mib: 4000\n    spike_limit_mib: 800\n", ""},
		{"memory_limiter min GC hard above the soft default", "0.166.0", "processors", "memory_limiter",
			"    check_interval: 1s\n    limit_mib: 100\n    min_gc_interval_when_hard_limited: 20s\n",
			"min_gc_interval_when_soft_limited (10s) must not be smaller than min_gc_interval_when_hard_limited (20s)."},
		{"memory_limiter min GC soft above the max default", "0.166.0", "processors", "memory_limiter",
			"    check_interval: 1s\n    limit_mib: 100\n    min_gc_interval_when_soft_limited: 60s\n",
			"max_gc_interval_when_soft_limited (30s) must not be smaller than min_gc_interval_when_soft_limited (60s)."},
		{"memory_limiter min GC soft above the max, before max existed", "0.146.0", "processors", "memory_limiter",
			"    check_interval: 1s\n    limit_mib: 100\n    min_gc_interval_when_soft_limited: 60s\n", ""},
		{"memory_limiter max GC soft below max hard", "0.166.0", "processors", "memory_limiter",
			"    check_interval: 1s\n    limit_mib: 100\n    min_gc_interval_when_soft_limited: 5s\n    max_gc_interval_when_soft_limited: 20s\n",
			"max_gc_interval_when_soft_limited (20s) must not be smaller than max_gc_interval_when_hard_limited (30s)."},
		{"memory_limiter max GC soft 0 turns the maximum off", "0.166.0", "processors", "memory_limiter",
			"    check_interval: 1s\n    limit_mib: 100\n    min_gc_interval_when_soft_limited: 60s\n    max_gc_interval_when_soft_limited: 0s\n", ""},

		// OTLP receiver and exporter
		{"otlp receiver protocols empty", "0.166.0", "receivers", "otlp",
			"    protocols: {}\n", "The OTLP receiver needs at least one protocol."},
		{"otlp receiver protocols null", "0.166.0", "receivers", "otlp",
			"    protocols:\n", "The OTLP receiver needs at least one protocol."},
		{"otlp_http with only traces_endpoint", "0.166.0", "exporters", "otlp_http",
			"    traces_endpoint: https://otlp.example.invalid/v1/traces\n", ""},
		{"otlp_http without any endpoint", "0.166.0", "exporters", "otlp_http",
			"    compression: gzip\n", "Missing required field 'endpoint'."},
		{"otlphttp with only logs_endpoint in a traces pipeline", "0.146.0", "exporters", "otlphttp",
			"    logs_endpoint: https://otlp.example.invalid/v1/logs\n", "Exporter 'otlphttp' is used in pipeline 'traces' but has neither endpoint nor traces_endpoint."},

		// load_balancing
		{"load_balancing routing_key attributes without attributes", "0.166.0", "exporters", "loadbalancing",
			"    routing_key: attributes\n    protocol:\n      otlp:\n        endpoint: x:4317\n    resolver:\n      static:\n        hostnames: [a:4317]\n",
			"routing_key: attributes needs routing_attributes."},
		{"load_balancing routing_attributes with another key", "0.166.0", "exporters", "loadbalancing",
			"    routing_key: service\n    routing_attributes: [a]\n    protocol:\n      otlp:\n        endpoint: x:4317\n    resolver:\n      static:\n        hostnames: [a:4317]\n",
			"routing_attributes is only used with routing_key: attributes."},
		{"load_balancing routing by attributes", "0.166.0", "exporters", "loadbalancing",
			"    routing_key: attributes\n    routing_attributes: [tenant]\n    protocol:\n      otlp:\n        endpoint: x:4317\n    resolver:\n      static:\n        hostnames: [a:4317]\n", ""},
		{"load_balancing routing_attributes with another key before v0.147.0", "0.146.0", "exporters", "loadbalancing",
			"    routing_key: service\n    routing_attributes: [a]\n    protocol:\n      otlp:\n        endpoint: x:4317\n    resolver:\n      static:\n        hostnames: [a:4317]\n", ""},
		{"load_balancing empty resolver", "0.166.0", "exporters", "loadbalancing",
			"    protocol:\n      otlp:\n        endpoint: x:4317\n    resolver: {}\n", "The resolver needs one of static, dns, k8s or aws_cloud_map."},

		// samplers
		{"probabilistic_sampler negative percentage", "0.166.0", "processors", "probabilistic_sampler",
			"    sampling_percentage: -5\n", "sampling_percentage must not be negative."},
		{"probabilistic_sampler precision 0", "0.166.0", "processors", "probabilistic_sampler",
			"    sampling_percentage: 5\n    sampling_precision: 0\n", "sampling_precision must be between 1 and 14."},
		{"probabilistic_sampler precision 15", "0.166.0", "processors", "probabilistic_sampler",
			"    sampling_percentage: 5\n    sampling_precision: 15\n", "sampling_precision must be between 1 and 14."},
		{"tail_sampling too many shards", "0.166.0", "processors", "tail_sampling",
			"    num_shards: 300\n    policies: [{name: a, type: always_sample}]\n", "num_shards must not be greater than 256."},

		// exporterhelper: retry_on_failure and sending_queue on any exporter
		{"retry max_interval above the default max_elapsed_time", "0.166.0", "exporters", "otlp_grpc",
			"    endpoint: x:4317\n    retry_on_failure:\n      max_interval: 600s\n",
			"max_interval (600s) must not be more than max_elapsed_time, which defaults to 5m."},
		{"retry max_elapsed_time below max_interval", "0.166.0", "exporters", "otlp_grpc",
			"    endpoint: x:4317\n    retry_on_failure:\n      max_interval: 60s\n      max_elapsed_time: 30s\n",
			"max_elapsed_time (30s) must not be less than max_interval (60s)."},
		{"retry max_elapsed_time 0 retries forever", "0.166.0", "exporters", "otlp_grpc",
			"    endpoint: x:4317\n    retry_on_failure:\n      max_elapsed_time: 0\n      max_interval: 600s\n", ""},
		{"retry disabled is still checked", "0.166.0", "exporters", "otlp_grpc",
			"    endpoint: x:4317\n    retry_on_failure:\n      enabled: false\n      max_interval: 600s\n", "must not be more than max_elapsed_time"},
		{"retry disabled was not checked before v0.156.0", "0.146.0", "exporters", "otlp",
			"    endpoint: x:4317\n    retry_on_failure:\n      enabled: false\n      max_interval: 600s\n", ""},
		{"retry with kafka's defaults, the usual ones", "0.166.0", "exporters", "kafka",
			"    retry_on_failure:\n      max_interval: 600s\n", "max_interval (600s) must not be more than max_elapsed_time, which defaults to 5m."},
		{"retry with an exporter's own defaults (sumologic: max_elapsed_time 1h)", "0.166.0", "exporters", "sumologic",
			"    endpoint: https://sumo.example.invalid\n    retry_on_failure:\n      max_interval: 600s\n", ""},
		{"queue_size 0", "0.166.0", "exporters", "otlp_grpc",
			"    endpoint: x:4317\n    sending_queue:\n      queue_size: 0\n", "queue_size must be greater than zero."},
		{"num_consumers 0", "0.166.0", "exporters", "otlp_grpc",
			"    endpoint: x:4317\n    sending_queue:\n      num_consumers: 0\n", "num_consumers must be greater than zero."},
		{"wait_for_result with storage", "0.166.0", "exporters", "otlp_grpc",
			"    endpoint: x:4317\n    sending_queue:\n      wait_for_result: true\n      storage: file_storage\n", "wait_for_result is not supported with a persistent queue"},
		{"queue batch max_size below the default min_size", "0.166.0", "exporters", "otlp_grpc",
			"    endpoint: x:4317\n    sending_queue:\n      batch:\n        max_size: 100\n", "max_size (100) must be greater than or equal to min_size, which defaults to 8192."},
		{"queue batch with defaults", "0.166.0", "exporters", "otlp_grpc",
			"    endpoint: x:4317\n    sending_queue:\n      batch: {}\n", ""},
		{"queue batch min_size above queue_size in another sizer", "0.166.0", "exporters", "otlp_grpc",
			"    endpoint: x:4317\n    sending_queue:\n      queue_size: 100\n      batch:\n        min_size: 200\n        max_size: 300\n", ""},
	}
	for _, c := range cases {
		r := Validate(reg, ruleConfig(c.section, c.id, c.block), c.version, "contrib")
		var errs []string
		for _, d := range r.Diagnostics {
			if d.Severity == SevError {
				errs = append(errs, d.Message)
			}
		}
		got := strings.Join(errs, "\n")
		switch {
		case c.want == "" && got != "":
			t.Errorf("%s: expected no errors, got:\n%s", c.name, got)
		case c.want != "" && !strings.Contains(got, c.want):
			t.Errorf("%s: expected %q, got:\n%s", c.name, c.want, messages(r))
		case c.want != "" && len(errs) != 1:
			t.Errorf("%s: expected one error, got:\n%s", c.name, got)
		}
	}
}

// The batch error Robert hit: it points at the field and says how to fix it.
func TestBatchMaxSizeDiagnostic(t *testing.T) {
	r := Validate(mustRegistry(t), ruleConfig("processors", "batch", "    send_batch_max_size: 128\n"), "0.166.0", "contrib")
	for _, d := range r.Diagnostics {
		if d.Severity != SevError {
			continue
		}
		if d.Path != "processors.batch.send_batch_max_size" || d.Line != 7 {
			t.Errorf("expected the error on send_batch_max_size (line 7), got %s at line %d", d.Path, d.Line)
		}
		if !strings.Contains(d.Hint, "Raise send_batch_max_size to at least send_batch_size, or set send_batch_size lower.") {
			t.Errorf("hint: %s", d.Hint)
		}
		return
	}
	t.Fatalf("no error:\n%s", messages(r))
}
