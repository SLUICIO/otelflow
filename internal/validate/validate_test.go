package validate

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/sluicio/otelflow/internal/registry"
)

const validConfig = `
receivers:
  otlp:
    protocols:
      grpc:
        endpoint: 0.0.0.0:4317
processors:
  batch:
    timeout: 200ms
exporters:
  otlphttp:
    endpoint: https://backend.example.com:4318
extensions:
  health_check:
service:
  extensions: [health_check]
  pipelines:
    traces:
      receivers: [otlp]
      processors: [batch]
      exporters: [otlphttp]
`

func mustRegistry(t *testing.T) *registry.Registry {
	t.Helper()
	reg, err := registry.Load()
	if err != nil {
		t.Fatal(err)
	}
	return reg
}

func messages(r Result) string {
	var sb strings.Builder
	for _, d := range r.Diagnostics {
		sb.WriteString(string(d.Severity) + ": " + d.Message)
		if d.Hint != "" {
			sb.WriteString(" (" + d.Hint + ")")
		}
		sb.WriteString("\n")
	}
	return sb.String()
}

func TestValidConfig(t *testing.T) {
	r := Validate(mustRegistry(t), validConfig, "0.127.0", "contrib")
	if !r.Valid {
		t.Fatalf("expected valid, got diagnostics:\n%s", messages(r))
	}
}

func TestScenarios(t *testing.T) {
	reg := mustRegistry(t)
	cases := []struct {
		name    string
		config  string
		version string
		valid   bool
		want    string // substring expected in some diagnostic message
	}{
		{
			name:    "filestats too old",
			version: "0.70.0",
			valid:   false,
			want:    "not available in v0.70.0 (added in v0.77.0)",
			config: `
receivers:
  filestats:
    include: /var/log/*.log
exporters:
  debug:
service:
  pipelines:
    metrics:
      receivers: [filestats]
      exporters: [debug]
`,
		},
		{
			name:    "jaeger exporter removed",
			version: "0.90.1",
			valid:   false,
			want:    "removed in v0.86.0",
			config: `
receivers:
  otlp:
    protocols: {grpc: {}}
exporters:
  jaeger:
    endpoint: jaeger:14250
service:
  pipelines:
    traces:
      receivers: [otlp]
      exporters: [jaeger]
`,
		},
		{
			name:    "logging exporter deprecated",
			version: "0.96.0",
			valid:   true,
			want:    "deprecated since v0.86.0",
			config: `
receivers:
  otlp:
    protocols: {grpc: {}}
exporters:
  logging:
service:
  pipelines:
    traces:
      receivers: [otlp]
      exporters: [logging]
`,
		},
		{
			name:    "signal mismatch filelog in traces",
			version: "0.127.0",
			valid:   false,
			want:    "does not support traces",
			config: `
receivers:
  filelog:
    include: [/var/log/app.log]
exporters:
  debug:
service:
  pipelines:
    traces:
      receivers: [filelog]
      exporters: [debug]
`,
		},
		{
			name:    "undefined exporter reference",
			version: "0.127.0",
			valid:   false,
			want:    "used in pipeline 'traces' but not defined",
			config: `
receivers:
  otlp:
    protocols: {grpc: {}}
service:
  pipelines:
    traces:
      receivers: [otlp]
      exporters: [otlphttp]
`,
		},
		{
			name:    "connector one-sided",
			version: "0.127.0",
			valid:   false,
			want:    "used as an exporter but never as a receiver",
			config: `
receivers:
  otlp:
    protocols: {grpc: {}}
exporters:
  debug:
connectors:
  spanmetrics:
service:
  pipelines:
    traces:
      receivers: [otlp]
      exporters: [spanmetrics, debug]
`,
		},
		{
			name:    "connector both roles ok",
			version: "0.127.0",
			valid:   true,
			want:    "",
			config: `
receivers:
  otlp:
    protocols: {grpc: {}}
exporters:
  debug:
connectors:
  spanmetrics:
service:
  pipelines:
    traces:
      receivers: [otlp]
      exporters: [spanmetrics]
    metrics:
      receivers: [spanmetrics]
      exporters: [debug]
`,
		},
		{
			name:    "connectors section too old",
			version: "0.70.0",
			valid:   false,
			want:    "'connectors' section is not supported",
			config: `
receivers:
  otlp:
    protocols: {grpc: {}}
exporters:
  otlp:
    endpoint: x:4317
connectors:
  forward:
service:
  pipelines:
    traces:
      receivers: [otlp]
      exporters: [otlp]
`,
		},
		{
			name:    "missing required field",
			version: "0.127.0",
			valid:   false,
			want:    "Missing required field 'include'",
			config: `
receivers:
  filestats:
    collection_interval: 30s
exporters:
  debug:
service:
  pipelines:
    metrics:
      receivers: [filestats]
      exporters: [debug]
`,
		},
		{
			name:    "enum violation",
			version: "0.127.0",
			valid:   false,
			want:    "must be one of: basic, normal, detailed",
			config: `
receivers:
  otlp:
    protocols: {grpc: {}}
exporters:
  debug:
    verbosity: loud
service:
  pipelines:
    traces:
      receivers: [otlp]
      exporters: [debug]
`,
		},
		{
			name:    "typo suggestion",
			version: "0.127.0",
			valid:   false,
			want:    "Did you mean 'batch'",
			config: `
receivers:
  otlp:
    protocols: {grpc: {}}
processors:
  bacth:
exporters:
  debug:
service:
  pipelines:
    traces:
      receivers: [otlp]
      processors: [bacth]
      exporters: [debug]
`,
		},
		{
			name:    "sluicio is not a real exporter type",
			version: "0.127.0",
			valid:   false,
			want:    "use an 'otlphttp' exporter with an 'Authorization: Bearer <token>' header",
			config: `
receivers:
  otlp:
    protocols: {grpc: {}}
exporters:
  sluicio:
    endpoint: https://ingest.sluicio.com
service:
  pipelines:
    traces:
      receivers: [otlp]
      exporters: [sluicio]
`,
		},
		{
			name:    "otlphttp sluicio preset output is valid",
			version: "0.70.0",
			valid:   true,
			want:    "",
			config: `
receivers:
  otlp:
    protocols: {grpc: {}}
exporters:
  otlphttp/sluicio:
    endpoint: https://ingest.sluicio.com
    headers:
      Authorization: Bearer ${env:SLUICIO_TOKEN}
    compression: gzip
service:
  pipelines:
    traces:
      receivers: [otlp]
      exporters: [otlphttp/sluicio]
`,
		},
		{
			name:    "exporter auth via extension is recognized",
			version: "0.127.0",
			valid:   true,
			want:    "",
			config: `
receivers:
  otlp:
    protocols: {http: {}}
exporters:
  otlphttp/grafana:
    endpoint: https://otlp.grafana.net/otlp
    auth:
      authenticator: basicauth/grafana_cloud
extensions:
  basicauth/grafana_cloud:
    client_auth:
      username: ${env:ID}
      password: ${env:KEY}
service:
  extensions: [basicauth/grafana_cloud]
  pipelines:
    traces:
      receivers: [otlp]
      exporters: [otlphttp/grafana]
`,
		},
		{
			name:    "metadata-corrected type is not gated (zipkin existed before its metadata fix)",
			version: "0.70.0",
			valid:   true,
			want:    "",
			config: `
receivers:
  zipkin:
exporters:
  otlp:
    endpoint: x:4317
service:
  pipelines:
    traces:
      receivers: [zipkin]
      exporters: [otlp]
`,
		},
		{
			name:    "renamed type flagged as a deprecated alias at new versions",
			version: "0.157.0",
			valid:   true,
			want:    "warning: The exporter 'otlphttp' was renamed to 'otlp_http' in v0.146.0; v0.157.0 still accepts the old name",
			config: `
receivers:
  otlp:
    protocols: {http: {}}
exporters:
  otlphttp/x:
    endpoint: https://x
service:
  pipelines:
    traces:
      receivers: [otlp]
      exporters: [otlphttp/x]
`,
		},
		{
			name:    "old type valid before rename",
			version: "0.140.0",
			valid:   true,
			want:    "",
			config: `
receivers:
  otlp:
    protocols: {http: {}}
exporters:
  otlphttp/x:
    endpoint: https://x
service:
  pipelines:
    traces:
      receivers: [otlp]
      exporters: [otlphttp/x]
`,
		},
		{
			name:    "new type valid after rename, gated before",
			version: "0.140.0",
			valid:   false,
			want:    "not available in v0.140.0 (added in v0.146.0)",
			config: `
receivers:
  otlp:
    protocols: {http: {}}
exporters:
  otlp_http/x:
    endpoint: https://x
service:
  pipelines:
    traces:
      receivers: [otlp]
      exporters: [otlp_http/x]
`,
		},
		{
			name:    "authenticator not defined",
			version: "0.127.0",
			valid:   false,
			want:    "authenticator 'basicauth/grafana' used by exporters.otlphttp/g is not defined",
			config: `
receivers:
  otlp:
    protocols: {http: {}}
exporters:
  otlphttp/g:
    endpoint: https://x
    auth:
      authenticator: basicauth/grafana
service:
  pipelines:
    traces:
      receivers: [otlp]
      exporters: [otlphttp/g]
`,
		},
		{
			name:    "authenticator defined but not enabled",
			version: "0.127.0",
			valid:   false,
			want:    "defined but not enabled. (Add 'basicauth/grafana' to service.extensions",
			config: `
receivers:
  otlp:
    protocols: {http: {}}
exporters:
  otlphttp/g:
    endpoint: https://x
    auth:
      authenticator: basicauth/grafana
extensions:
  basicauth/grafana:
    client_auth: {username: u, password: p}
service:
  pipelines:
    traces:
      receivers: [otlp]
      exporters: [otlphttp/g]
`,
		},
		{
			name:    "nested receiver protocol auth reference checked",
			version: "0.127.0",
			valid:   false,
			want:    "authenticator 'bearertokenauth/x' used by receivers.otlp is not defined",
			config: `
receivers:
  otlp:
    protocols:
      grpc:
        auth:
          authenticator: bearertokenauth/x
exporters:
  debug:
service:
  pipelines:
    traces:
      receivers: [otlp]
      exporters: [debug]
`,
		},
		{
			name:    "yaml syntax error",
			version: "0.127.0",
			valid:   false,
			want:    "YAML syntax error",
			config:  "receivers:\n  otlp:\n |bad",
		},
		{
			name:    "unused receiver warning stays valid",
			version: "0.127.0",
			valid:   true,
			want:    "defined but not used",
			config: `
receivers:
  otlp:
    protocols: {grpc: {}}
  zipkin:
exporters:
  debug:
service:
  pipelines:
    traces:
      receivers: [otlp]
      exporters: [debug]
`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := Validate(reg, tc.config, tc.version, "contrib")
			if r.Valid != tc.valid {
				t.Errorf("valid = %v, want %v; diagnostics:\n%s", r.Valid, tc.valid, messages(r))
			}
			if tc.want != "" && !strings.Contains(messages(r), tc.want) {
				t.Errorf("expected a diagnostic containing %q, got:\n%s", tc.want, messages(r))
			}
		})
	}
}

func TestDistributionChecks(t *testing.T) {
	reg := mustRegistry(t)
	cfg := `
receivers:
  filestats:
    include: /var/log/*.log
exporters:
  debug:
service:
  pipelines:
    metrics:
      receivers: [filestats]
      exporters: [debug]
`
	if r := Validate(reg, cfg, "0.127.0", "contrib"); !r.Valid {
		t.Errorf("expected valid under contrib, got:\n%s", messages(r))
	}
	r := Validate(reg, cfg, "0.127.0", "core")
	if r.Valid {
		t.Fatal("expected invalid under core")
	}
	if !strings.Contains(messages(r), "not part of the core distribution") {
		t.Errorf("expected distribution diagnostic, got:\n%s", messages(r))
	}
}

func TestDiagnosticsCarryLines(t *testing.T) {
	r := Validate(mustRegistry(t), `receivers:
  bogus_receiver:
exporters:
  debug:
service:
  pipelines:
    traces:
      receivers: [bogus_receiver]
      exporters: [debug]
`, "0.127.0", "contrib")
	found := false
	for _, d := range r.Diagnostics {
		if strings.Contains(d.Message, "Unknown receiver type") {
			found = true
			if d.Line != 2 {
				t.Errorf("expected line 2, got %d", d.Line)
			}
		}
	}
	if !found {
		t.Fatalf("missing unknown-type diagnostic:\n%s", messages(r))
	}
}

func TestExporterHelperFields(t *testing.T) {
	// sending_queue / retry_on_failure / timeout come from the collector's
	// exporter helper and must be accepted on network exporters.
	r := Validate(mustRegistry(t), `receivers:
  otlp:
    protocols:
      grpc:
exporters:
  otlp_http:
    endpoint: https://backend.example.com:4318
    sending_queue:
      enabled: true
      queue_size: 5000
      storage: file_storage
    retry_on_failure:
      max_elapsed_time: 600s
    timeout: 10s
service:
  pipelines:
    traces:
      receivers: [otlp]
      exporters: [otlp_http]
`, "0.158.0", "contrib")
	if !r.Valid {
		t.Errorf("exporter helper fields should validate, got:\n%s", messages(r))
	}

	// Typos inside the helper blocks still get flagged.
	r = Validate(mustRegistry(t), `receivers:
  otlp:
    protocols:
      grpc:
exporters:
  otlp_http:
    endpoint: https://x:4318
    sending_queue:
      queue_sized: 10
service:
  pipelines:
    traces:
      receivers: [otlp]
      exporters: [otlp_http]
`, "0.158.0", "contrib")
	if !strings.Contains(messages(r), "queue_sized") {
		t.Errorf("expected unrecognized-field warning for queue_sized, got:\n%s", messages(r))
	}
}

func TestScraperAndComponentSpecificHelpers(t *testing.T) {
	// Scraper helper on polling receivers; PRW's own queue; ES's own retry.
	r := Validate(mustRegistry(t), `receivers:
  host_metrics:
    collection_interval: 30s
    initial_delay: 5s
    timeout: 10s
    scrapers:
      cpu:
exporters:
  prometheus_remote_write:
    endpoint: https://prw.example.com/api/v1/write
    remote_write_queue:
      queue_size: 20000
    retry_on_failure:
      max_elapsed_time: 120s
    wal:
      directory: /var/lib/otelcol/wal
    max_batch_size_bytes: 1000000
  elasticsearch:
    endpoints: [https://es.example.com:9200]
    num_workers: 4
    flush:
      interval: 10s
    retry:
      max_retries: 5
      retry_on_status: [429, 503]
    mapping:
      mode: otel
service:
  pipelines:
    metrics:
      receivers: [host_metrics]
      exporters: [prometheus_remote_write]
    logs/es:
      receivers: [host_metrics]
      exporters: [elasticsearch]
`, "0.158.0", "contrib")
	// logs/es pipeline: host_metrics is metrics-only, so expect exactly that
	// signal error and nothing about the helper fields.
	for _, d := range r.Diagnostics {
		if strings.Contains(d.Message, "Unrecognized field") {
			t.Errorf("helper field flagged: %s", d.Message)
		}
	}

	// PRW must NOT accept the common sending_queue — it has its own.
	r = Validate(mustRegistry(t), `receivers:
  otlp:
    protocols:
      grpc:
exporters:
  prometheus_remote_write:
    endpoint: https://prw.example.com/api/v1/write
    sending_queue:
      enabled: true
service:
  pipelines:
    metrics:
      receivers: [otlp]
      exporters: [prometheus_remote_write]
`, "0.158.0", "contrib")
	if !strings.Contains(messages(r), "sending_queue") {
		t.Errorf("expected sending_queue to be flagged on prometheus_remote_write:\n%s", messages(r))
	}
}

func TestAuditedSchemaAdditions(t *testing.T) {
	// Fields added by the v0.158.0 upstream audit across several components.
	r := Validate(mustRegistry(t), `receivers:
  kafka:
    brokers: [localhost:9092]
    tls:
      insecure: false
    header_extraction:
      extract_headers: true
    logs:
      topics: [otlp_logs]
processors:
  batch:
    metadata_keys: [tenant_id]
    metadata_cardinality_limit: 500
  tail_sampling:
    decision_wait: 10s
    policies: []
    decision_cache:
      sampled_cache_size: 1000
exporters:
  prometheus:
    endpoint: 0.0.0.0:8889
    add_metric_suffixes: false
    metric_expiration: 10m
  splunk_hec:
    token: x
    endpoint: https://splunk:8088
    heartbeat:
      interval: 30s
service:
  pipelines:
    traces:
      receivers: [kafka]
      processors: [tail_sampling]
      exporters: [splunk_hec]
    metrics:
      receivers: [kafka]
      processors: [batch]
      exporters: [prometheus]
`, "0.158.0", "contrib")
	for _, d := range r.Diagnostics {
		if strings.Contains(d.Message, "Unrecognized field") {
			t.Errorf("audited field flagged: %s", d.Message)
		}
	}
}

func TestRenameFixPayload(t *testing.T) {
	r := Validate(mustRegistry(t), `receivers:
  filestats/disk:
exporters:
  debug:
service:
  pipelines:
    metrics:
      receivers: [filestats/disk]
      exporters: [debug]
`, "0.158.0", "contrib")
	var fix *Fix
	for _, d := range r.Diagnostics {
		if d.Fix != nil {
			fix = d.Fix
		}
	}
	if fix == nil {
		t.Fatalf("expected a rename fix, got:\n%s", messages(r))
	}
	if fix.Type != "rename" || fix.Section != "receivers" || fix.From != "filestats/disk" || fix.To != "file_stats/disk" {
		t.Errorf("unexpected fix payload: %+v", fix)
	}
}

func TestFilterLegacyMatchAndOTLPHTTPServerFields(t *testing.T) {
	// User-reported gaps: filter's legacy include/exclude match syntax and
	// confighttp server fields on the otlp receiver (verified against the
	// v0.158.0 config structs).
	r := Validate(mustRegistry(t), `receivers:
  otlp:
    protocols:
      http:
        max_request_body_size: 20971520
        cors:
          allowed_origins: [https://*.example.com]
        tls:
          cert_file: /certs/server.crt
          key_file: /certs/server.key
      grpc:
        max_recv_msg_size_mib: 16
        keepalive:
          server_parameters:
            max_connection_idle: 11s
processors:
  filter:
    spans:
      exclude:
        match_type: strict
        services: [healthcheck]
    metrics:
      exclude:
        match_type: strict
        metric_names: [system.cpu.time]
    log_conditions:
      - log.severity_number < SEVERITY_NUMBER_WARN
exporters:
  debug:
service:
  pipelines:
    metrics:
      receivers: [otlp]
      processors: [filter]
      exporters: [debug]
`, "0.158.0", "contrib")
	for _, d := range r.Diagnostics {
		if strings.Contains(d.Message, "Unrecognized field") {
			t.Errorf("field flagged: %s", d.Message)
		}
	}
}

func TestServiceTelemetrySchema(t *testing.T) {
	base := `receivers:
  otlp:
    protocols:
      grpc:
exporters:
  debug:
service:
  telemetry:
%s
  pipelines:
    traces:
      receivers: [otlp]
      exporters: [debug]
`
	valid := Validate(mustRegistry(t), fmt.Sprintf(base, `    logs:
      level: debug
      encoding: json
      sampling:
        initial: 10
    metrics:
      level: detailed
      readers:
        - periodic:
            exporter:
              otlp:
                endpoint: https://x:4318
    traces:
      propagators: [tracecontext, b3]`), "0.158.0", "contrib")
	for _, d := range valid.Diagnostics {
		if strings.Contains(d.Path, "service.telemetry") {
			t.Errorf("valid telemetry flagged: %s", d.Message)
		}
	}

	invalid := Validate(mustRegistry(t), fmt.Sprintf(base, `    metrics:
      levl: detailed
    logs:
      encoding: yaml`), "0.158.0", "contrib")
	msgs := messages(invalid)
	if !strings.Contains(msgs, "levl") {
		t.Errorf("telemetry typo not flagged:\n%s", msgs)
	}
	if !strings.Contains(msgs, "must be one of: console, json") {
		t.Errorf("bad encoding enum not flagged:\n%s", msgs)
	}
}

func TestRenameChains(t *testing.T) {
	// sqlserverreceiver → sqlserver → sql_server: every name must be valid
	// exactly in its own version span (the 0.163.0 regen regression), the
	// previous name staying accepted as a deprecated alias.
	base := `receivers:
  %s:
exporters:
  debug:
service:
  pipelines:
    metrics:
      receivers: [%s]
      exporters: [debug]
`
	cases := []struct {
		typ, version string
		valid        bool
		hint         string
	}{
		{"sqlserver", "0.152.0", true, ""},
		{"sqlserver", "0.163.0", true, "renamed to 'sql_server' in v0.163.0"},
		{"sql_server", "0.158.0", false, "v0.163.0"},
		{"sql_server", "0.163.0", true, ""},
		{"azureeventhub", "0.120.0", true, ""},
	}
	for _, c := range cases {
		r := Validate(mustRegistry(t), fmt.Sprintf(base, c.typ, c.typ), c.version, "contrib")
		if r.Valid != c.valid {
			t.Errorf("%s@%s: valid=%v, want %v:\n%s", c.typ, c.version, r.Valid, c.valid, messages(r))
		}
		if c.hint != "" && !strings.Contains(messages(r), c.hint) {
			t.Errorf("%s@%s: missing %q in:\n%s", c.typ, c.version, c.hint, messages(r))
		}
	}
}

// otlpHTTPConfig wraps exporter settings for an otlp_http exporter in a
// minimal valid pipeline.
func otlpHTTPConfig(settings string) string {
	return `receivers:
  otlp:
    protocols:
      grpc:
exporters:
  otlp_http:
    endpoint: https://backend.example.com:4318
` + settings + `
service:
  pipelines:
    traces:
      receivers: [otlp]
      exporters: [otlp_http]
`
}

func TestHeadersAsNameValueList(t *testing.T) {
	// confighttp/configgrpc client headers are a configopaque.MapList since
	// v0.139.0: a map or a list of name/value pairs. The collector reports
	// them as the list.
	list := otlpHTTPConfig(`    headers:
      - name: Authorization
        value: "Bearer ${env:TOKEN}"`)
	if r := Validate(mustRegistry(t), list, "0.166.0", "contrib"); len(r.Diagnostics) > 0 {
		t.Errorf("headers as a list should validate at v0.166.0, got:\n%s", messages(r))
	}
	asMap := otlpHTTPConfig(`    headers:
      Authorization: "Bearer ${env:TOKEN}"`)
	if r := Validate(mustRegistry(t), asMap, "0.166.0", "contrib"); len(r.Diagnostics) > 0 {
		t.Errorf("headers as a map should still validate, got:\n%s", messages(r))
	}

	// Before v0.139.0 only the map works, and the hint says when the list does.
	r := Validate(mustRegistry(t), strings.ReplaceAll(list, "otlp_http", "otlphttp"), "0.138.0", "contrib")
	if msgs := messages(r); r.Valid || !strings.Contains(msgs, "'headers' must be a mapping") || !strings.Contains(msgs, "v0.139.0 and newer also accept it as a list") {
		t.Errorf("headers as a list should fail at v0.138.0 with a version hint, got:\n%s", msgs)
	}

	// Entries of the list are still checked.
	r = Validate(mustRegistry(t), otlpHTTPConfig(`    headers:
      - nam: Authorization
        value: x`), "0.166.0", "contrib")
	if !strings.Contains(messages(r), "Unrecognized field 'nam'") {
		t.Errorf("typo in a header entry not flagged:\n%s", messages(r))
	}
}

func TestEmptySizer(t *testing.T) {
	// The collector writes a default sizer back out as {}; read in, {} is
	// that default again.
	r := Validate(mustRegistry(t), otlpHTTPConfig(`    sending_queue:
      sizer: {}
      batch:
        flush_timeout: 1s
        sizer: {}`), "0.166.0", "contrib")
	if len(r.Diagnostics) > 0 {
		t.Errorf("sizer: {} should validate, got:\n%s", messages(r))
	}

	r = Validate(mustRegistry(t), otlpHTTPConfig(`    sending_queue:
      sizer: {kind: items}`), "0.166.0", "contrib")
	if !strings.Contains(messages(r), "'sizer' must be empty ({})") {
		t.Errorf("a non-empty sizer mapping should be an error, got:\n%s", messages(r))
	}
	r = Validate(mustRegistry(t), otlpHTTPConfig(`    sending_queue:
      sizer: lines`), "0.166.0", "contrib")
	if !strings.Contains(messages(r), "'sizer' must be one of: requests, items, bytes") {
		t.Errorf("an unknown sizer should still be an error, got:\n%s", messages(r))
	}
}

func TestTelemetryLevelsInAnyCase(t *testing.T) {
	// configtelemetry levels parse case-insensitively, and the collector
	// reports them capitalised (level: Normal, verbosity: Detailed).
	cfg := `receivers:
  otlp:
    protocols:
      grpc:
exporters:
  debug:
    verbosity: Detailed
service:
  telemetry:
    metrics:
      level: Normal
    traces:
      level: BASIC
  pipelines:
    traces:
      receivers: [otlp]
      exporters: [debug]
`
	if r := Validate(mustRegistry(t), cfg, "0.166.0", "contrib"); len(r.Diagnostics) > 0 {
		t.Errorf("capitalised levels should validate, got:\n%s", messages(r))
	}
	r := Validate(mustRegistry(t), strings.Replace(cfg, "level: Normal", "level: Loud", 1), "0.166.0", "contrib")
	if !strings.Contains(messages(r), "'level' must be one of: none, basic, normal, detailed") {
		t.Errorf("an unknown level should still be an error, got:\n%s", messages(r))
	}
}

const hostMetricsWithoutScrapers = `receivers:
  host_metrics:
    collection_interval: 30s
exporters:
  debug:
service:
  pipelines:
    metrics:
      receivers: [host_metrics]
      exporters: [debug]
`

func TestHostMetricsWithoutScrapersIsAnErrorAsWritten(t *testing.T) {
	// The collector refuses to start: "must specify at least one scraper".
	r := Validate(mustRegistry(t), hostMetricsWithoutScrapers, "0.166.0", "contrib")
	if r.Valid || !strings.Contains(messages(r), "Missing required field 'scrapers'") {
		t.Errorf("host_metrics without scrapers should be an error as written, got:\n%s", messages(r))
	}
}

func TestHostMetricsWithoutScrapersInEffectiveConfig(t *testing.T) {
	// The collector never reports scrapers in its effective configuration.
	r := ValidateWith(mustRegistry(t), hostMetricsWithoutScrapers, Options{Version: "0.166.0", Distribution: "contrib", Effective: true})
	if len(r.Diagnostics) > 0 {
		t.Errorf("an effective configuration without scrapers should validate, got:\n%s", messages(r))
	}
}

func TestVersionGatedFields(t *testing.T) {
	reg := mustRegistry(t)
	keepalive := otlpHTTPConfig(`    keepalive:
      max_idle_conns: 10`)
	flat := otlpHTTPConfig(`    max_idle_conns: 10`)
	cases := []struct {
		name, config, version, want string
	}{
		{"keepalive section at v0.166.0", keepalive, "0.166.0", ""},
		{"keepalive section before it existed", keepalive, "0.159.0", "Field 'keepalive' is not available in v0.159.0 (added in v0.160.0)."},
		{"flat field while deprecated", flat, "0.164.0", ""},
		{"flat field after its removal", flat, "0.165.0", "Field 'max_idle_conns' was removed in v0.165.0"},
	}
	for _, c := range cases {
		r := Validate(reg, c.config, c.version, "contrib")
		msgs := messages(r)
		if c.want == "" && len(r.Diagnostics) > 0 {
			t.Errorf("%s: expected no diagnostics, got:\n%s", c.name, msgs)
		}
		if c.want != "" && (r.Valid || !strings.Contains(msgs, c.want)) {
			t.Errorf("%s: expected error %q, got:\n%s", c.name, c.want, msgs)
		}
	}
}

func TestEffectiveConfigRelaxations(t *testing.T) {
	// Every field in an effective configuration is one the collector wrote,
	// so an unknown one is a gap in the schema, and "" is an unset field.
	cfg := otlpHTTPConfig(`    compression: ""
    some_new_field: 1
    max_idle_conns: 10`)
	written := messages(Validate(mustRegistry(t), cfg, "0.166.0", "contrib"))
	for _, want := range []string{"'compression' must be one of", "Unrecognized field 'some_new_field'", "Field 'max_idle_conns' was removed"} {
		if !strings.Contains(written, want) {
			t.Errorf("as written, expected %q, got:\n%s", want, written)
		}
	}
	r := ValidateWith(mustRegistry(t), cfg, Options{Version: "0.166.0", Distribution: "contrib", Effective: true})
	if len(r.Diagnostics) > 0 {
		t.Errorf("effective: expected no diagnostics, got:\n%s", messages(r))
	}

	// Everything else is still checked.
	r = ValidateWith(mustRegistry(t), otlpHTTPConfig(`    compression: brotli`), Options{Version: "0.166.0", Distribution: "contrib", Effective: true})
	if r.Valid {
		t.Errorf("effective: a wrong enum value should still be an error, got:\n%s", messages(r))
	}
}

func TestEffectiveConfigFromCollector(t *testing.T) {
	// What otelcol-contrib v0.166.0 itself prints for a working
	// configuration: in effective mode not one diagnostic; as written, only
	// the scrapers the collector leaves out.
	b, err := os.ReadFile("testdata/effective-v0.166.0.yaml")
	if err != nil {
		t.Fatal(err)
	}
	reg := mustRegistry(t)
	if r := ValidateWith(reg, string(b), Options{Version: "0.166.0", Distribution: "contrib", Effective: true}); len(r.Diagnostics) > 0 {
		t.Errorf("effective: expected no diagnostics, got:\n%s", messages(r))
	}
	r := Validate(reg, string(b), "0.166.0", "contrib")
	if len(r.Diagnostics) != 1 || !strings.Contains(r.Diagnostics[0].Message, "Missing required field 'scrapers'") {
		t.Errorf("as written: expected only the missing scrapers, got:\n%s", messages(r))
	}
}

func TestDeprecatedTypeAliases(t *testing.T) {
	// A rename keeps the old type name registered as a deprecated alias,
	// which otelcol-contrib accepts (and logs a warning for) until the
	// alias is dropped. Each case below was checked with
	// `otelcol-contrib validate` against the real collector image.
	reg := mustRegistry(t)
	pipeline := map[registry.Kind]string{
		registry.KindReceiver: `receivers:
  %s:
%s
exporters:
  debug:
service:
  pipelines:
    %s:
      receivers: [%s]
      exporters: [debug]
`,
		registry.KindProcessor: `receivers:
  otlp:
    protocols: {grpc: {}}
processors:
  %s:
%s
exporters:
  debug:
service:
  pipelines:
    %s:
      receivers: [otlp]
      processors: [%s]
      exporters: [debug]
`,
		registry.KindExporter: `receivers:
  otlp:
    protocols: {grpc: {}}
exporters:
  %s:
%s
service:
  pipelines:
    %s:
      receivers: [otlp]
      exporters: [%s]
`,
	}
	// Minimal settings each type requires, so only the type name is at issue.
	bodies := map[string]string{
		"otlp":                  "    endpoint: backend:4317",
		"otlphttp":              "    endpoint: https://backend:4318",
		"loadbalancing":         "    resolver:\n      static:\n        hostnames: [backend-1:4317]",
		"prometheusremotewrite": "    endpoint: https://backend/api/v1/write",
		"resourcedetection":     "    detectors: [env]",
		"filelog":               "    include: [/var/log/app.log]",
		"httpcheck":             "    targets:\n      - endpoint: http://localhost:8080",
	}
	cases := []struct {
		name     string
		kind     registry.Kind
		id       string
		signal   string
		version  string
		valid    bool
		warning  string // substring of the expected warning ("" = none)
		error    string // substring of the expected error ("" = none)
		renameTo string // expected rename fix target ("" = none)
	}{
		{"otlp exporter as an alias", registry.KindExporter, "otlp", "traces", "0.166.0", true,
			"The exporter 'otlp' was renamed to 'otlp_grpc' in v0.146.0; v0.166.0 still accepts the old name", "", "otlp_grpc"},
		{"alias keeps the instance name", registry.KindExporter, "otlp/backend", "logs", "0.166.0", true,
			"renamed to 'otlp_grpc'", "", "otlp_grpc/backend"},
		{"otlphttp exporter as an alias", registry.KindExporter, "otlphttp", "traces", "0.157.0", true,
			"renamed to 'otlp_http' in v0.146.0", "", "otlp_http"},
		{"load balancing exporter", registry.KindExporter, "loadbalancing", "traces", "0.166.0", true,
			"renamed to 'load_balancing' in v0.157.0", "", "load_balancing"},
		{"prometheus remote write exporter", registry.KindExporter, "prometheusremotewrite", "metrics", "0.166.0", true,
			"renamed to 'prometheus_remote_write' in v0.157.0", "", "prometheus_remote_write"},
		{"resource detection processor", registry.KindProcessor, "resourcedetection", "metrics", "0.166.0", true,
			"renamed to 'resource_detection' in v0.157.0", "", "resource_detection"},
		{"k8s attributes processor", registry.KindProcessor, "k8sattributes", "traces", "0.146.0", true,
			"renamed to 'k8s_attributes' in v0.146.0", "", "k8s_attributes"},
		{"filelog receiver", registry.KindReceiver, "filelog", "logs", "0.166.0", true,
			"renamed to 'file_log' in v0.152.0", "", "file_log"},
		{"httpcheck receiver", registry.KindReceiver, "httpcheck", "metrics", "0.166.0", true,
			"renamed to 'http_check' in v0.152.0", "", "http_check"},
		{"second rename of a chain", registry.KindReceiver, "sqlserver", "metrics", "0.163.0", true,
			"renamed to 'sql_server' in v0.163.0", "", "sql_server"},
		{"old name before the rename", registry.KindExporter, "otlp", "traces", "0.140.0", true, "", "", ""},
		{"first name of a chain has no alias", registry.KindReceiver, "sqlserverreceiver", "metrics", "0.163.0", false,
			"", "Unknown receiver type", ""},
		{"rename without an alias", registry.KindReceiver, "awslambda", "logs", "0.166.0", false,
			"", "The receiver 'awslambda' was removed in v0.152.0", "aws_lambda"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			body := bodies[componentType(c.id)]
			r := Validate(reg, fmt.Sprintf(pipeline[c.kind], c.id, body, c.signal, c.id), c.version, "contrib")
			if r.Valid != c.valid {
				t.Errorf("valid=%v, want %v:\n%s", r.Valid, c.valid, messages(r))
			}
			var warning, errMsg string
			var fix *Fix
			for _, d := range r.Diagnostics {
				if !strings.HasPrefix(d.Path, string(c.kind)+"s.") {
					continue
				}
				switch d.Severity {
				case SevWarning:
					warning += d.Message + "\n"
				case SevError:
					errMsg += d.Message + "\n"
				}
				if d.Fix != nil {
					fix = d.Fix
				}
			}
			if c.warning == "" && warning != "" {
				t.Errorf("unexpected warning:\n%s", warning)
			}
			if c.warning != "" && !strings.Contains(warning, c.warning) {
				t.Errorf("missing warning %q in:\n%s", c.warning, messages(r))
			}
			if c.error != "" && !strings.Contains(errMsg, c.error) {
				t.Errorf("missing error %q in:\n%s", c.error, messages(r))
			}
			switch {
			case c.renameTo == "" && fix != nil:
				t.Errorf("unexpected fix %+v", fix)
			case c.renameTo != "" && (fix == nil || fix.To != c.renameTo || fix.From != c.id):
				t.Errorf("fix = %+v, want %s → %s", fix, c.id, c.renameTo)
			}
		})
	}
}

func TestDeprecatedAliasAcrossKinds(t *testing.T) {
	// Connectors and extensions register aliases too (verified with
	// otelcol-contrib 0.166.0: spanmetrics and basicauth both load).
	r := Validate(mustRegistry(t), `receivers:
  otlp:
    protocols: {grpc: {}}
exporters:
  debug:
connectors:
  spanmetrics:
extensions:
  basicauth:
    client_auth:
      username: user
      password: ${env:PASSWORD}
service:
  extensions: [basicauth]
  pipelines:
    traces:
      receivers: [otlp]
      exporters: [spanmetrics]
    metrics:
      receivers: [spanmetrics]
      exporters: [debug]
`, "0.166.0", "contrib")
	if !r.Valid {
		t.Fatalf("expected valid, got:\n%s", messages(r))
	}
	msgs := messages(r)
	for _, want := range []string{"renamed to 'span_metrics' in v0.152.0", "renamed to 'basic_auth' in v0.166.0"} {
		if !strings.Contains(msgs, want) {
			t.Errorf("missing %q in:\n%s", want, msgs)
		}
	}
}

func TestDeprecatedAliasRemoved(t *testing.T) {
	// No alias in the supported grid has been dropped yet, so the error once
	// it is gone is checked on a registry built for the purpose.
	reg := &registry.Registry{
		Versions: []string{"0.140.0", "0.150.0", "0.160.0"},
		Components: []registry.Component{
			{Type: "nop", Kind: registry.KindReceiver, Signals: []string{"traces"}, Added: "0.140.0"},
			{Type: "oldname", Kind: registry.KindExporter, Signals: []string{"traces"}, Added: "0.140.0",
				RenamedTo: "new_name", RenamedIn: "0.150.0", Deprecated: "0.150.0", Removed: "0.160.0"},
			{Type: "new_name", Kind: registry.KindExporter, Signals: []string{"traces"}, Added: "0.150.0"},
		},
	}
	config := `receivers:
  nop:
exporters:
  oldname/x:
service:
  pipelines:
    traces:
      receivers: [nop]
      exporters: [oldname/x]
`
	cases := []struct {
		version string
		valid   bool
		want    string
	}{
		{"0.140.0", true, ""},
		{"0.150.0", true, "warning: The exporter 'oldname' was renamed to 'new_name' in v0.150.0; v0.150.0 still accepts the old name as a deprecated alias. (Rename it to 'new_name': v0.160.0 no longer accepts 'oldname'.)"},
		{"0.160.0", false, "error: The exporter 'oldname' was removed in v0.160.0 and does not exist in v0.160.0. (It was renamed to 'new_name' in v0.150.0 — update the type name.)"},
	}
	for _, c := range cases {
		r := Validate(reg, config, c.version, "contrib")
		msgs := messages(r)
		if r.Valid != c.valid || (c.want == "" && msgs != "") || !strings.Contains(msgs, c.want) {
			t.Errorf("v%s: valid=%v, want %v and %q, got:\n%s", c.version, r.Valid, c.valid, c.want, msgs)
		}
	}
}

func TestV0166FieldsAsWritten(t *testing.T) {
	// Fields otelcol-contrib v0.166.0 has, found by validating what it
	// prints with print-config; each was once an "Unrecognized field".
	r := Validate(mustRegistry(t), `receivers:
  otlp:
    protocols:
      grpc:
        tls:
          cert_file: /c.pem
          key_file: /k.pem
          client_ca_file: /ca.pem
          client_ca_file_reload: true
  postgresql:
    endpoint: localhost:5432
    username: u
    password: ${env:PG_PASSWORD}
    connect_database: postgres
    resource_attributes:
      postgresql.database.name:
        enabled: true
  redis:
    endpoint: localhost:6379
    transport: tcp
    metrics:
      redis.clients.connected:
        enabled: true
    resource_attributes:
      server.address:
        enabled: true
processors:
  k8s_attributes:
    context: kind-dev
    kube_api_qps: 7.5
    kube_api_burst: 20
    kubelet:
      enabled: true
      poll_interval: 30s
  redaction:
    allow_all_keys: true
    masking_string: '[MASKED]'
  tail_sampling:
    num_shards: 4
    policies: []
exporters:
  kafka:
    brokers: [localhost:9092]
    conn_idle_timeout: 1m
    dial_timeout: 5s
    rack_id: rack-a
    signal_header: true
    use_leader_epoch: false
  clickhouse:
    endpoint: tcp://localhost:9000
    database_engine:
      name: Replicated
      params: "'/clickhouse/{database}', '{shard}', '{replica}'"
  elasticsearch:
    endpoints: [https://localhost:9200]
    compression_params:
      level: 5
    version_detection:
      enabled: false
    mapping:
      allowed_modes: [otel, ecs]
    retry:
      retry_on_document_status: [429]
  prometheus:
    endpoint: 0.0.0.0:8889
    resource_constant_labels:
      included: ["service.*"]
      excluded: [service.instance.id]
    resource_to_telemetry_conversion:
      exclude_service_attributes: true
service:
  pipelines:
    traces:
      receivers: [otlp]
      processors: [k8s_attributes, redaction, tail_sampling]
      exporters: [kafka, clickhouse, elasticsearch]
    metrics:
      receivers: [postgresql, redis]
      exporters: [prometheus]
`, "0.166.0", "contrib")
	for _, d := range r.Diagnostics {
		if d.Severity == SevError || strings.Contains(d.Message, "Unrecognized field") {
			t.Errorf("unexpected: %s", d.Message)
		}
	}
}

func TestFieldShapesAsWritten(t *testing.T) {
	// Shapes the collector accepts that the curated schemas once rejected.
	reg := mustRegistry(t)
	cases := []struct{ name, config string }{
		{"transform statements as plain strings", `processors:
  transform:
    trace_statements:
      - set(span.name, "x")
    log_statements:
      - context: log
        conditions: ['severity_number < 9']
        statements: ['set(body, "x")']
        shared_cache: true`},
		{"kubeletstats metric groups and labels", `receivers:
  kubelet_stats:
    auth_type: serviceAccount
    metric_groups: [container, pod, node, volume]
    extra_metadata_labels: [container.id]`},
		{"cumulativetodelta initial_value by name and as a collector prints it", `processors:
  cumulative_to_delta:
    initial_value: keep
  cumulative_to_delta/printed:
    initial_value: 0`},
		{"prometheus_remote_write endpoint in the nested http block", `exporters:
  prometheus_remote_write:
    protobuf_message: io.prometheus.write.v2.Request
    http:
      endpoint: https://prom.example.invalid/api/v1/write`},
		{"stanza byte sizes with a unit", `receivers:
  file_log:
    include: [/var/log/*.log]
    max_log_size: 1MiB
    fingerprint_size: 1kb
    poll_interval: 500ms
    multiline:
      line_start_pattern: '^\d{4}'`},
		{"component IDs given as strings", `processors:
  tail_sampling:
    tail_storage: file_storage
    policies: []
exporters:
  file:
    path: /tmp/out
    encoding: otlp_encoding`},
	}
	for _, c := range cases {
		r := Validate(reg, c.config, "0.166.0", "contrib")
		for _, d := range r.Diagnostics {
			if !strings.HasPrefix(d.Path, "receivers.") && !strings.HasPrefix(d.Path, "processors.") && !strings.HasPrefix(d.Path, "exporters.") {
				continue // no service section in these snippets
			}
			if d.Severity == SevError || strings.Contains(d.Message, "Unrecognized field") {
				t.Errorf("%s: unexpected: %s", c.name, d.Message)
			}
		}
	}
}

func TestFieldVersionsFromChangelog(t *testing.T) {
	reg := mustRegistry(t)
	cases := []struct {
		name, config, version, want string
	}{
		{"kafka dial_timeout before v0.164.0", `exporters:
  kafka:
    dial_timeout: 5s`, "0.163.0", "Field 'dial_timeout' is not available in v0.163.0 (added in v0.164.0)."},
		{"redaction masking_string before v0.165.0", `processors:
  redaction:
    masking_string: x`, "0.164.0", "Field 'masking_string' is not available in v0.164.0 (added in v0.165.0)."},
		{"transform flatten_data after its removal", `processors:
  transform:
    flatten_data: true`, "0.165.0", "Field 'flatten_data' was removed in v0.165.0"},
		{"transform plain statements before v0.119.0", `processors:
  transform:
    trace_statements:
      - set(span.name, "x")`, "0.115.1", "Collector v0.119.0 and newer also accept it as a single value."},
	}
	for _, c := range cases {
		msgs := messages(Validate(reg, c.config, c.version, "contrib"))
		if !strings.Contains(msgs, c.want) {
			t.Errorf("%s: expected %q, got:\n%s", c.name, c.want, msgs)
		}
	}
}

func TestComponentFieldsFromCollector(t *testing.T) {
	// components-v0.166.0.source.yaml sets fields across commonly used
	// components; the collector accepts it. As written it is clean, and so
	// is what the collector prints for it, in effective mode and (apart
	// from the "" it writes for unset enums) as written.
	reg := mustRegistry(t)
	src, err := os.ReadFile("testdata/components-v0.166.0.source.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if r := Validate(reg, string(src), "0.166.0", "contrib"); len(r.Diagnostics) > 0 {
		t.Errorf("source: expected no diagnostics, got:\n%s", messages(r))
	}
	printed, err := os.ReadFile("testdata/components-v0.166.0.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if r := ValidateWith(reg, string(printed), Options{Version: "0.166.0", Distribution: "contrib", Effective: true}); len(r.Diagnostics) > 0 {
		t.Errorf("effective: expected no diagnostics, got:\n%s", messages(r))
	}
	for _, d := range Validate(reg, string(printed), "0.166.0", "contrib").Diagnostics {
		if !strings.Contains(d.Message, "must be one of") {
			t.Errorf("printed, as written: unexpected: %s", d.Message)
		}
	}
}

func TestComponentIDs(t *testing.T) {
	// The collector's own rules (component.ID); each case was checked with
	// otelcol-contrib 0.166.0 validate.
	reg := mustRegistry(t)
	cases := []struct {
		id    string
		valid bool
	}{
		{"transform/drop-noise", true},
		{"transform/a.b_c/d", true},
		{"transform/ünïcode", true},
		{"transform/(x)", true},
		{"transform/a:b", true},
		{"transform/a@b", true},
		{"transform/a b", false},
		{"transform/a+b", false},
		{"transform/a$b", false},
		{"transform/a|b", false},
		{"transform/a~b", false},
		{"transform/", false},
		{"9transform", false},
	}
	for _, c := range cases {
		cfg := "receivers:\n  otlp:\n    protocols:\n      grpc:\nprocessors:\n  \"" + c.id + "\":\nexporters:\n  debug:\n" +
			"service:\n  pipelines:\n    traces:\n      receivers: [otlp]\n      processors: [\"" + c.id + "\"]\n      exporters: [debug]\n"
		msgs := messages(Validate(reg, cfg, "0.166.0", "contrib"))
		if got := !strings.Contains(msgs, "Invalid component ID"); got != c.valid {
			t.Errorf("%q: valid %v, want %v:\n%s", c.id, got, c.valid, msgs)
		}
	}
}

func TestInvalidComponentIDReportedOnce(t *testing.T) {
	// A component defined under an ID the collector refuses gets one error,
	// at its definition; its references are not also undefined.
	reg := mustRegistry(t)
	cfg := `receivers:
  otlp/a b:
    protocols:
      grpc:
processors:
  batch/a+b:
exporters:
  debug:
connectors:
  forward/a|b:
extensions:
  health_check/a~b:
service:
  extensions: [health_check/a~b]
  pipelines:
    traces:
      receivers: [otlp/a b]
      processors: [batch/a+b]
      exporters: [forward/a|b]
    traces/out:
      receivers: [forward/a|b]
      exporters: [debug]
`
	var errs []string
	for _, d := range Validate(reg, cfg, "0.166.0", "contrib").Diagnostics {
		if d.Severity == SevError {
			errs = append(errs, d.Message)
		}
	}
	if len(errs) != 4 {
		t.Fatalf("want 4 errors, one per invalid ID, got %d:\n%s", len(errs), strings.Join(errs, "\n"))
	}
	for _, e := range errs {
		if !strings.HasPrefix(e, "Invalid component ID") {
			t.Errorf("unexpected error: %s", e)
		}
	}
}

func TestRemovedFields(t *testing.T) {
	// Fields the collector rejects from some version on ("has invalid
	// keys"), which the curated schemas went on accepting. The versions come
	// from the config structs at consecutive release tags; otelcol-contrib
	// 0.146.0, 0.157.0 and 0.166.0 agree on every field.
	reg := mustRegistry(t)
	const kafkaRecv, kafkaExp, es = "receivers:\n  kafka:\n    ", "exporters:\n  kafka:\n    ", "exporters:\n  elasticsearch:\n    "
	cases := []struct{ config, field, last, removed string }{
		{kafkaRecv + "topic: x", "topic", "0.140.0", "0.141.0"},
		{kafkaRecv + "encoding: otlp_proto", "encoding", "0.140.0", "0.141.0"},
		{kafkaRecv + "default_fetch_size: 1", "default_fetch_size", "0.143.0", "0.144.0"},
		{kafkaRecv + "logs: {topic: x}", "topic", "0.146.0", "0.147.0"},
		{kafkaRecv + "metrics: {topic: x}", "topic", "0.146.0", "0.147.0"},
		{kafkaRecv + "traces: {topic: x}", "topic", "0.146.0", "0.147.0"},
		{kafkaRecv + "traces: {exclude_topic: x}", "exclude_topic", "0.146.0", "0.147.0"},
		{kafkaRecv + "group_rebalance_strategy: range", "group_rebalance_strategy", "0.159.0", "0.160.0"},
		{kafkaRecv + "resolve_canonical_bootstrap_servers_only: true", "resolve_canonical_bootstrap_servers_only", "0.159.0", "0.160.0"},
		{kafkaExp + "topic: x", "topic", "0.147.0", "0.148.0"},
		{kafkaExp + "encoding: otlp_proto", "encoding", "0.147.0", "0.148.0"},
		{kafkaExp + "resolve_canonical_bootstrap_servers_only: true", "resolve_canonical_bootstrap_servers_only", "0.159.0", "0.160.0"},
		{es + "num_workers: 4", "num_workers", "0.161.0", "0.162.0"},
		{es + "flush: {interval: 10s}", "flush", "0.161.0", "0.162.0"},
		{es + "mapping: {mode: otel}", "mode", "0.164.0", "0.165.0"},
		{es + "logs_dynamic_index: {enabled: true}", "logs_dynamic_index", "0.164.0", "0.165.0"},
		{es + "metrics_dynamic_index: {enabled: true}", "metrics_dynamic_index", "0.164.0", "0.165.0"},
		{es + "traces_dynamic_index: {enabled: true}", "traces_dynamic_index", "0.164.0", "0.165.0"},
		{"connectors:\n  routing:\n    table: []\n    match_once: true", "match_once", "0.119.0", "0.120.0"},
	}
	for _, c := range cases {
		mention := "ield '" + c.field + "'"
		if msgs := messages(Validate(reg, c.config+"\n", c.last, "contrib")); strings.Contains(msgs, mention) {
			t.Errorf("%s at v%s: expected it to be accepted, got:\n%s", c.config, c.last, msgs)
		}
		want := "Field '" + c.field + "' was removed in v" + c.removed
		for _, version := range []string{c.removed, "0.166.0"} {
			if msgs := messages(Validate(reg, c.config+"\n", version, "contrib")); !strings.Contains(msgs, want) {
				t.Errorf("%s at v%s: expected %q, got:\n%s", c.config, version, want, msgs)
			}
		}
	}

	// Fields no release ever had.
	for field, config := range map[string]string{
		"auto_commit": kafkaRecv + "auto_commit: {enable: true}",
		"auth":        "exporters:\n  load_balancing:\n    auth: {authenticator: x}",
		"dynatrace":   "processors:\n  resource_detection:\n    dynatrace: {}",
	} {
		if msgs := messages(Validate(reg, config+"\n", "0.166.0", "contrib")); !strings.Contains(msgs, "Unrecognized field '"+field+"'") {
			t.Errorf("%s: expected it to be unrecognized, got:\n%s", field, msgs)
		}
	}

	// The replacements.
	for _, config := range []string{
		kafkaRecv + "logs: {topics: [x], exclude_topics: [y], encoding: otlp_proto}",
		kafkaRecv + "group_rebalance_strategies: [range]",
		kafkaRecv + "autocommit: {enable: true}",
		kafkaExp + "logs: {topic: x, encoding: otlp_proto}",
	} {
		if msgs := messages(Validate(reg, config+"\n", "0.166.0", "contrib")); strings.Contains(msgs, "ield '") {
			t.Errorf("%s: expected it to be accepted, got:\n%s", config, msgs)
		}
	}
}
