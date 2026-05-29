# OTel Exec Receiver — Build Spec

## Overview

Build a production-quality OpenTelemetry Collector receiver named `execreceiver` that executes
configured commands on a schedule, captures their stdout, parses the output into OTel metrics
or logs using a pluggable parser system, and feeds the results into the collector pipeline.

This is intended for eventual upstream contribution to `opentelemetry-collector-contrib`, so
code quality, test coverage, and adherence to OTel contrib conventions are first-class concerns.

---

## Repository Structure

Scaffold as a standalone Go module that can be built into a custom collector using `ocb`
(OpenTelemetry Collector Builder), and also run/tested independently.

```
otelcol-exec-receiver/
├── execreceiver/
│   ├── config.go               # Config structs + Validate()
│   ├── config_test.go
│   ├── factory.go              # component.Factory, NewFactory()
│   ├── factory_test.go
│   ├── receiver.go             # execReceiver struct, Start/Shutdown
│   ├── receiver_test.go
│   ├── runner.go               # per-script execution loop + goroutine management
│   ├── runner_test.go
│   ├── parser/
│   │   ├── parser.go           # OutputParser interface
│   │   ├── graphite.go         # graphite parser + tests
│   │   ├── graphite_test.go
│   │   ├── prometheus.go       # prometheus text format parser + tests
│   │   ├── prometheus_test.go
│   │   ├── json_metrics.go     # json metrics parser + tests
│   │   ├── json_metrics_test.go
│   │   ├── json_logs.go        # json logs parser + tests
│   │   ├── json_logs_test.go
│   │   ├── plaintext.go        # plaintext/regex log parser + tests
│   │   ├── plaintext_test.go
│   │   ├── logfmt.go           # logfmt parser + tests
│   │   └── logfmt_test.go
│   ├── internal/
│   │   └── metadata/
│   │       └── generated_status.go   # component metadata (as per contrib conventions)
│   ├── metadata.yaml           # OTel contrib component metadata
│   ├── README.md
│   └── testdata/
│       ├── config.yaml         # example valid config for tests
│       └── scripts/            # dummy scripts used in integration tests
│           ├── emit_graphite.sh
│           ├── emit_prometheus.sh
│           └── emit_json.sh
├── cmd/
│   └── otelcol-exec/
│       ├── main.go             # custom collector binary with execreceiver baked in
│       ├── builder-config.yaml # ocb builder config
│       └── otelcol-config.yaml # example full collector config
├── go.mod
├── go.sum
├── Makefile
└── README.md
```

---

## Go Module

```
module github.com/bantex01/execreceiver

go 1.21
```

Key dependencies (use latest stable at time of build):
- `go.opentelemetry.io/collector/component`
- `go.opentelemetry.io/collector/consumer`
- `go.opentelemetry.io/collector/pdata`
- `go.opentelemetry.io/collector/receiver`
- `go.opentelemetry.io/collector/confmap`
- `github.com/prometheus/common/expfmt` — for prometheus text format parsing
- `github.com/go-logfmt/logfmt` — for logfmt parsing
- `go.uber.org/zap` — logging (provided by collector, don't import separately)
- `github.com/stretchr/testify` — test assertions

---

## Phase 1 — Core Receiver + Graphite Parser

### 1.1 Config (`config.go`)

```go
// ScriptConfig defines a single executable entry
type ScriptConfig struct {
    // Command is the binary or script path to execute
    Command string `mapstructure:"command"`

    // Args are optional command-line arguments
    Args []string `mapstructure:"args"`

    // Interval is how frequently the command is executed (default: 60s)
    Interval time.Duration `mapstructure:"interval"`

    // Timeout is the max execution time before the process is killed (default: 30s)
    Timeout time.Duration `mapstructure:"timeout"`

    // Output determines the pipeline signal: "metrics" or "logs"
    Output OutputType `mapstructure:"output"`

    // Parser selects the output parser: "graphite", "prometheus", "json_metrics",
    // "json_logs", "plaintext", "logfmt"
    Parser ParserType `mapstructure:"parser"`

    // ResourceAttributes are added to all emitted data points as resource attributes
    ResourceAttributes map[string]string `mapstructure:"resource_attributes"`

    // Parser-specific config blocks (only the relevant one is used)
    Graphite   *GraphiteConfig   `mapstructure:"graphite"`
    Prometheus *PrometheusConfig `mapstructure:"prometheus"`
    JSONMetrics *JSONMetricsConfig `mapstructure:"json_metrics"`
    JSONLogs   *JSONLogsConfig   `mapstructure:"json_logs"`
    Plaintext  *PlaintextConfig  `mapstructure:"plaintext"`
    Logfmt     *LogfmtConfig     `mapstructure:"logfmt"`
}

type Config struct {
    Scripts []ScriptConfig `mapstructure:"scripts"`
}

type OutputType string
const (
    OutputMetrics OutputType = "metrics"
    OutputLogs    OutputType = "logs"
)

type ParserType string
const (
    ParserGraphite    ParserType = "graphite"
    ParserPrometheus  ParserType = "prometheus"
    ParserJSONMetrics ParserType = "json_metrics"
    ParserJSONLogs    ParserType = "json_logs"
    ParserPlaintext   ParserType = "plaintext"
    ParserLogfmt      ParserType = "logfmt"
)
```

**Validation rules** (implement in `Validate() error`):
- `Command` must not be empty
- `Interval` must be > 0
- `Timeout` must be > 0 and < `Interval`
- `Output` must be a valid `OutputType`
- `Parser` must be a valid `ParserType`
- `Output=metrics` requires parser to be one of: `graphite`, `prometheus`, `json_metrics`
- `Output=logs` requires parser to be one of: `json_logs`, `plaintext`, `logfmt`
- If `Parser=graphite`, a `Graphite` config block must be present
- At least one script must be configured

Default values (set in `createDefaultConfig()`):
- `Interval`: 60s
- `Timeout`: 30s

### 1.2 Parser Interface (`parser/parser.go`)

```go
package parser

import (
    "go.opentelemetry.io/collector/pdata/plog"
    "go.opentelemetry.io/collector/pdata/pmetric"
)

// MetricsParser parses raw command output into OTel metrics
type MetricsParser interface {
    ParseMetrics(output []byte) (pmetric.Metrics, error)
}

// LogsParser parses raw command output into OTel logs
type LogsParser interface {
    ParseLogs(output []byte) (plog.Logs, error)
}
```

### 1.3 Graphite Parser (`parser/graphite.go`)

Graphite line format:
```
metric.path.here value unix_timestamp
```

Multi-line output (one metric per line) must be handled. Empty lines and comment lines
(starting with `#`) must be skipped silently.

```go
type GraphiteConfig struct {
    // Templates map dot-notation path segments to OTel metric/attribute structure.
    // Follows Telegraf-compatible template syntax:
    //   "env.host.measurement.field*"
    // Segments can be:
    //   "measurement"  — contributes to metric name (multiple segments joined with "_")
    //   "field"        — becomes the metric field/data point attribute "field"
    //   "field*"       — greedy: consumes remaining segments as field
    //   any other word — treated as a tag/attribute name (value = that path segment)
    //   "_"            — skip this segment
    Templates []string `mapstructure:"templates"`

    // DefaultTags are added to every metric as resource attributes
    DefaultTags map[string]string `mapstructure:"default_tags"`

    // Separator used to join measurement segments (default: "_")
    Separator string `mapstructure:"separator"`
}
```

**Template matching logic:**
1. Split the metric path by `.`
2. Find the best matching template (most specific match wins — most non-wildcard segments)
3. Apply the template to extract: metric name, field name, tag key=value pairs
4. Construct a `pmetric.Gauge` data point (graphite has no metric type info, default to Gauge)
5. Set timestamp from the unix timestamp in the line
6. Set value as double
7. Apply extracted tags as data point attributes
8. Apply `DefaultTags` as resource attributes

**Error handling:**
- Lines that fail to parse (wrong field count, non-numeric value, non-numeric timestamp)
  should be skipped with a warning log, not cause the whole parse to fail
- Return a partial result if some lines parse successfully

**OTel data model mapping:**
- Each unique metric name becomes a separate `pmetric.Metric` entry
- Multiple data points for the same metric name in one execution are grouped
- Resource: set `service.name` = command basename, plus any `DefaultTags`
- Scope: name = `"github.com/bantex01/execreceiver"`

### 1.4 Runner (`runner.go`)

```go
type scriptRunner struct {
    cfg        ScriptConfig
    logger     *zap.Logger
    mConsumer  consumer.Metrics  // nil if output=logs
    lConsumer  consumer.Logs     // nil if output=metrics
    mParser    parser.MetricsParser
    lParser    parser.LogsParser
    stopCh     chan struct{}
    wg         sync.WaitGroup
}
```

Execution loop:
1. Run immediately on `Start()` (don't wait for first tick)
2. Then run on every `Interval` tick
3. On each run:
   a. Create `exec.CommandContext` with `Timeout`-derived context
   b. Capture stdout into a buffer
   c. Capture stderr separately — log each line at WARN level with `zap`, include
      command name. Do not send stderr into the pipeline.
   d. Wait for process exit
   e. If exit code != 0: log at ERROR level with exit code and stderr, skip parsing,
      increment `exec_errors_total` internal metric (see observability section)
   f. If stdout is empty: log at DEBUG, skip parsing
   g. Parse stdout using configured parser
   h. On parse error: log at ERROR, increment `parse_errors_total`, skip sending
   i. Send parsed data to consumer
4. On `Shutdown()`: close `stopCh`, wait for goroutine to exit with a deadline

**Process handling:**
- Use `exec.CommandContext` — context cancellation must kill the process group, not just
  the parent process. Use `cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}` and
  kill the process group on timeout.
- On non-Linux platforms (darwin for dev), handle gracefully — attempt `cmd.Process.Kill()`

### 1.5 Receiver (`receiver.go`)

```go
type execReceiver struct {
    cfg        *Config
    logger     *zap.Logger
    mConsumer  consumer.Metrics
    lConsumer  consumer.Logs
    runners    []*scriptRunner
}

func (r *execReceiver) Start(ctx context.Context, host component.Host) error
func (r *execReceiver) Shutdown(ctx context.Context) error
```

`Start()` must:
1. Validate that required consumers are set (metrics consumer if any script uses
   `output=metrics`, logs consumer if any uses `output=logs`)
2. Build the parser for each script config
3. Construct a `scriptRunner` per script config
4. Start each runner's goroutine

### 1.6 Factory (`factory.go`)

```go
const typeStr = "exec"
const stability = component.StabilityLevelDevelopment

func NewFactory() receiver.Factory {
    return receiver.NewFactory(
        component.MustNewType(typeStr),
        createDefaultConfig,
        receiver.WithMetrics(createMetricsReceiver, stability),
        receiver.WithLogs(createLogsReceiver, stability),
    )
}
```

Note: The factory must register for both metrics and logs signals. The receiver itself
handles routing based on per-script `output` config. Both `createMetricsReceiver` and
`createLogsReceiver` return the same `execReceiver` instance (use a shared instance
pattern or handle both consumers in one receiver struct).

**Important**: A single `execReceiver` instance may need to serve both a metrics pipeline
and a logs pipeline simultaneously (if scripts have mixed output types). Handle this:
- The factory functions should check if an instance already exists for the given config
  and return the same one (fan-out pattern), OR
- Accept both consumers in the receiver and route internally based on script config.
- Recommended: accept both consumers internally. Use `builder.WithMetrics` +
  `builder.WithLogs` optional wiring and nil-check in Start.

### 1.7 Internal Observability

The receiver must expose its own operational metrics via the collector's telemetry system.
Use `go.opentelemetry.io/collector/receiver` telemetry conventions.

Metrics to expose (as OTel SDK instruments on the collector's own meter):
- `execreceiver.exec_errors_total` (counter) — commands that exited non-zero
  - attributes: `command` (basename), `exit_code`
- `execreceiver.parse_errors_total` (counter) — parse failures
  - attributes: `command` (basename), `parser`
- `execreceiver.exec_duration_seconds` (histogram) — command wall-clock time
  - attributes: `command` (basename)
- `execreceiver.lines_parsed_total` (counter) — successfully parsed lines/records
  - attributes: `command` (basename), `parser`

---

## Phase 2 — Additional Parsers

Implement after Phase 1 is working end-to-end.

### 2.1 Prometheus Text Format Parser (`parser/prometheus.go`)

Use `github.com/prometheus/common/expfmt` to parse Prometheus text exposition format.

```go
type PrometheusConfig struct {
    // If true, convert _total suffix counters to OTel Sum (monotonic).
    // If false, everything becomes a Gauge. Default: true.
    InferTypes bool `mapstructure:"infer_types"`
}
```

Mapping:
- Prometheus `counter` (or `_total` suffix) → `pmetric.MetricTypeSum` (monotonic=true,
  cumulative temporality)
- Prometheus `gauge` → `pmetric.MetricTypeGauge`
- Prometheus `histogram` → `pmetric.MetricTypeHistogram`
- Prometheus `summary` → `pmetric.MetricTypeSummary`
- Labels → data point attributes
- `# HELP` → metric description
- `# TYPE` → metric type hint

### 2.2 JSON Metrics Parser (`parser/json_metrics.go`)

Handles two JSON shapes:

**Single object per line (NDJSON):**
```json
{"name": "cpu.usage", "value": 0.72, "ts": 1716900000, "host": "web01"}
```

**Array:**
```json
[{"name": "cpu.usage", "value": 0.72, "ts": 1716900000}]
```

```go
type JSONMetricsConfig struct {
    // Field name containing the metric name (required)
    MetricNameField string `mapstructure:"metric_name_field"`

    // Field name containing the numeric value (required)
    ValueField string `mapstructure:"value_field"`

    // Field name containing unix timestamp (optional, defaults to now)
    TimestampField string `mapstructure:"timestamp_field"`

    // TimestampUnit: "s", "ms", "us", "ns" (default: "s")
    TimestampUnit string `mapstructure:"timestamp_unit"`

    // All other fields are treated as data point attributes
    // Unless listed in ExcludeFields
    ExcludeFields []string `mapstructure:"exclude_fields"`
}
```

All metrics become Gauges.

### 2.3 JSON Logs Parser (`parser/json_logs.go`)

Handles NDJSON or JSON array. Each object becomes a log record.

```go
type JSONLogsConfig struct {
    // Field to use as log body (default: entire JSON object as string)
    BodyField string `mapstructure:"body_field"`

    // Field to use as severity text (optional)
    SeverityTextField string `mapstructure:"severity_text_field"`

    // Field to use as timestamp (optional, defaults to now)
    TimestampField string `mapstructure:"timestamp_field"`

    // TimestampUnit: "s", "ms", "us", "ns" (default: "s")
    TimestampUnit string `mapstructure:"timestamp_unit"`

    // All other fields become log record attributes
}
```

Severity mapping (case-insensitive):
- `"trace"`, `"trace2"`, `"trace3"`, `"trace4"` → `plog.SeverityNumberTrace`
- `"debug"`, `"dbg"` → `plog.SeverityNumberDebug`
- `"info"`, `"information"` → `plog.SeverityNumberInfo`
- `"warn"`, `"warning"` → `plog.SeverityNumberWarn`
- `"error"`, `"err"` → `plog.SeverityNumberError`
- `"fatal"`, `"crit"`, `"critical"` → `plog.SeverityNumberFatal`

### 2.4 Plaintext / Regex Log Parser (`parser/plaintext.go`)

Each line of stdout becomes a log record.

```go
type PlaintextConfig struct {
    // Optional regex to extract named groups from each line.
    // Named groups become log record attributes.
    // If a group named "body" exists, it becomes the log body.
    // If a group named "severity" exists, it's parsed as severity.
    // If a group named "timestamp" exists, parsed with TimestampLayout.
    // Lines not matching the regex are emitted with the full line as body.
    Regex string `mapstructure:"regex"`

    // Go time layout string for timestamp parsing (e.g. "2006-01-02T15:04:05Z07:00")
    TimestampLayout string `mapstructure:"timestamp_layout"`

    // If true, lines not matching Regex are dropped. Default: false
    DropNonMatching bool `mapstructure:"drop_non_matching"`
}
```

### 2.5 Logfmt Parser (`parser/logfmt.go`)

Each line is parsed as logfmt (`key=value key2="value with spaces"`).

```go
type LogfmtConfig struct {
    // Key whose value becomes the log body (default: "msg" or "message")
    BodyKey string `mapstructure:"body_key"`

    // Key whose value is used as severity (default: "level")
    SeverityKey string `mapstructure:"severity_key"`

    // Key whose value is used as timestamp (default: "ts" or "time")
    TimestampKey string `mapstructure:"timestamp_key"`

    // Go time layout for timestamp parsing
    TimestampLayout string `mapstructure:"timestamp_layout"`
}
```

Use `github.com/go-logfmt/logfmt` for parsing.

---

## Phase 3 — Custom Collector Binary + Integration Tests

### 3.1 Custom Collector (`cmd/otelcol-exec/main.go`)

Build a minimal custom collector using `go.opentelemetry.io/collector/otelcol` that
includes:
- `execreceiver` (this project)
- `otlpexporter`
- `debugexporter`
- `loggingexporter`
- `batchprocessor`
- `memorylimiterprocessor`

Use `ocb` builder config (`builder-config.yaml`) to define the distribution. Include a
`Makefile` target `make build-collector` that runs `ocb` to produce the binary.

### 3.2 Example Config (`cmd/otelcol-exec/otelcol-config.yaml`)

```yaml
receivers:
  exec:
    scripts:
      # Graphite metrics example
      - command: "/opt/adapters/queue-drain"
        args: ["--format", "graphite"]
        interval: 30s
        timeout: 25s
        output: metrics
        parser: graphite
        resource_attributes:
          environment: production
          team: platform
        graphite:
          separator: "_"
          templates:
            - "env.host.measurement.field*"
          default_tags:
            source: "queue-drain"

      # Prometheus metrics example
      - command: "/usr/local/bin/custom-check"
        interval: 60s
        timeout: 10s
        output: metrics
        parser: prometheus
        prometheus:
          infer_types: true

      # JSON logs example
      - command: "/opt/scripts/audit-log-fetcher.sh"
        interval: 300s
        timeout: 60s
        output: logs
        parser: json_logs
        json_logs:
          body_field: "message"
          severity_text_field: "level"
          timestamp_field: "timestamp"
          timestamp_unit: "s"

      # Plaintext with regex example
      - command: "/usr/bin/last"
        interval: 3600s
        timeout: 5s
        output: logs
        parser: plaintext
        plaintext:
          regex: '^(?P<user>\S+)\s+(?P<tty>\S+)\s+(?P<host>\S+)\s+(?P<body>.+)$'
          drop_non_matching: true

processors:
  batch:
    timeout: 10s
  memory_limiter:
    limit_mib: 256

exporters:
  debug:
    verbosity: detailed
  otlp:
    endpoint: "localhost:4317"
    tls:
      insecure: true

service:
  pipelines:
    metrics:
      receivers: [exec]
      processors: [memory_limiter, batch]
      exporters: [debug, otlp]
    logs:
      receivers: [exec]
      processors: [memory_limiter, batch]
      exporters: [debug, otlp]
```

### 3.3 Integration Tests

Create integration tests in `execreceiver/integration_test.go` (build tag `integration`).

Tests must:
1. Spin up an `execReceiver` with real scripts from `testdata/scripts/`
2. Use an in-process `consumertest.NewNopMetricsConsumer()` / `consumertest.NewNopLogsConsumer()`
   or a capturing consumer to assert received data
3. Assert correct metric names, values, timestamps, attributes after one execution cycle
4. Test timeout handling: script that sleeps > timeout should be killed, error metric incremented
5. Test non-zero exit: verify error is logged, no data emitted, error metric incremented
6. Test empty stdout: verify no data emitted, no error

Test scripts in `testdata/scripts/`:

`emit_graphite.sh`:
```bash
#!/bin/bash
echo "servers.web01.cpu.usage 0.72 $(date +%s)"
echo "servers.web01.memory.used_bytes 1073741824 $(date +%s)"
echo "servers.web01.disk.read_ops 42 $(date +%s)"
```

`emit_prometheus.sh`:
```bash
#!/bin/bash
cat <<'EOF'
# HELP http_requests_total Total HTTP requests
# TYPE http_requests_total counter
http_requests_total{method="get",code="200"} 1234 
http_requests_total{method="post",code="201"} 56
# HELP process_memory_bytes Current memory usage
# TYPE process_memory_bytes gauge
process_memory_bytes 104857600
EOF
```

`emit_json.sh`:
```bash
#!/bin/bash
echo '{"name":"queue.depth","value":42,"ts":'$(date +%s)',"queue":"payments"}'
echo '{"name":"queue.latency_ms","value":12.5,"ts":'$(date +%s)',"queue":"payments"}'
```

`sleep_forever.sh`:
```bash
#!/bin/bash
sleep 300
```

`exit_nonzero.sh`:
```bash
#!/bin/bash
echo "something went wrong" >&2
exit 1
```

---

## Testing Requirements

All phases must maintain:
- Unit test coverage > 80% on parser packages
- All config validation paths tested
- Table-driven tests for all parsers covering: valid input, empty input, partial parse
  (some lines valid, some invalid), malformed input
- `go vet`, `staticcheck` clean
- No use of `t.Skip()` except for platform-specific tests (mark clearly)

---

## Makefile Targets

```makefile
.PHONY: build test lint generate tidy collector

build:
	go build ./...

test:
	go test ./... -race -count=1

test-integration:
	go test ./... -tags integration -race -count=1

lint:
	golangci-lint run ./...

generate:
	go generate ./...

tidy:
	go mod tidy

collector:
	ocb --config cmd/otelcol-exec/builder-config.yaml
```

---

## metadata.yaml (OTel contrib conventions)

```yaml
type: exec
scope_name: github.com/bantex01/execreceiver

status:
  class: receiver
  stability:
    development: [metrics, logs]
  distributions: []
  codeowners:
    active: [yourusername]

tests:
  config:
```

---

## Implementation Notes for Claude Code

1. **Build Phase 1 first and get it working end-to-end** before moving to Phase 2 parsers.
   The graphite parser + exec loop + factory is the critical path.

2. **OTel pdata construction** — when building `pmetric.Metrics`:
   - Always call `metrics.ResourceMetrics().AppendEmpty()`
   - Set resource attributes before appending scope metrics
   - Use `pcommon.NewTimestampFromTime(t)` for timestamps
   - Graphite values are always float64 — use `dp.SetDoubleValue()`

3. **Process group killing** — on Linux use:
   ```go
   cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
   // on timeout:
   syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
   ```
   Guard with `//go:build linux` build tags. Provide a fallback using `cmd.Process.Kill()`
   for darwin.

4. **Factory shared instance problem** — the cleanest approach for handling both metrics
   and logs consumers is to have the factory create one receiver that accepts an optional
   metrics consumer and an optional logs consumer. Register both `WithMetrics` and
   `WithLogs` in the factory, using the same underlying struct. Store both consumers on
   the receiver and nil-check when routing output.

5. **Graphite template engine** — implement this yourself rather than pulling in Telegraf
   as a dependency. The logic is simple: split on `.`, zip with template segments, classify
   each segment's role. A segment that is a known keyword (`measurement`, `field`, `_`) has
   special handling; anything else is a tag name whose value is that path segment's value.

6. **Don't over-engineer the initial runner** — a simple `time.NewTicker` + `select` loop
   in a goroutine per script is correct. Avoid worker pools or shared executors in Phase 1.

7. **Collector version pinning** — at time of build, check the latest stable
   `go.opentelemetry.io/collector/*` version and pin all collector components to the same
   version. Mismatched versions cause subtle interface incompatibilities.
