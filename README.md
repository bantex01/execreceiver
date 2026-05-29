# execreceiver

An OpenTelemetry Collector receiver that executes configured commands on a schedule,
captures their stdout, and feeds the parsed output into metrics or logs pipelines.

**Status:** Development
**Signals:** Metrics, Logs
**Module:** `github.com/bantex01/execreceiver`
**OTel Collector:** v1.59.0 / v0.153.0 · **Go:** 1.25

---

## Table of Contents

- [Use Cases](#use-cases)
- [Quick Start](#quick-start)
- [Configuration](#configuration)
  - [Script options](#script-options)
  - [Parser: graphite](#parser-graphite)
  - [Parser: prometheus](#parser-prometheus)
  - [Parser: json\_metrics](#parser-json_metrics)
  - [Parser: json\_logs](#parser-json_logs)
  - [Parser: plaintext](#parser-plaintext)
  - [Parser: logfmt](#parser-logfmt)
- [Output Signal Routing](#output-signal-routing)
- [Telemetry Port Conflicts](#telemetry-port-conflicts)
- [Internal Observability](#internal-observability)
- [Building a Collector](#building-a-collector)
- [Development](#development)

---

## Use Cases

- Wrap legacy monitoring scripts that emit Graphite or Prometheus text format
- Pull metrics from tools with no native OTel support but that can write to stdout
- Collect structured log events from scripts (JSON, logfmt, plaintext with regex)
- Bridge cron-style health checks into an OTel pipeline without modifying the scripts

---

## Quick Start

```yaml
receivers:
  exec:
    scripts:
      - command: "/opt/adapters/queue-drain"
        args: ["--format", "graphite"]
        interval: 30s
        timeout: 25s
        output: metrics
        parser: graphite
        graphite:
          separator: "_"
          templates:
            - "env.host.measurement.field*"

exporters:
  debug:
    verbosity: detailed

service:
  telemetry:
    metrics:
      level: none   # disable internal Prometheus endpoint if port 8888 is in use
  pipelines:
    metrics:
      receivers: [exec]
      exporters: [debug]
```

---

## Configuration

### Script options

```yaml
scripts:
  - command: "/path/to/script"        # required
    args: ["--flag", "value"]
    interval: 60s                     # how often to run (default: 60s)
    timeout: 10s                      # kill deadline, must be < interval (default: 30s)
    output: metrics                   # metrics | logs  (required)
    parser: graphite                  # required — see sections below
    resource_attributes:              # added to every emitted data point
      environment: production
      team: platform
    graphite:                         # only the block matching parser is used
      ...
```

| Field                 | Type              | Default | Description |
|-----------------------|-------------------|---------|-------------|
| `command`             | string            | —       | Path to binary or script. **Required.** |
| `args`                | list of strings   | `[]`    | Arguments passed to the command |
| `interval`            | duration          | `60s`   | How often the command runs |
| `timeout`             | duration          | `30s`   | Max execution time before the process (and all its children) are killed. Must be less than `interval`. |
| `output`              | `metrics`\|`logs` | —       | Pipeline signal to feed. **Required.** |
| `parser`              | string            | —       | Parser for stdout. **Required.** |
| `resource_attributes` | map[string]string | `{}`    | Added to every emitted data point as resource attributes |

**Parser / output compatibility:**

| Parser         | Output  |
|----------------|---------|
| `graphite`     | metrics |
| `prometheus`   | metrics |
| `json_metrics` | metrics |
| `json_logs`    | logs    |
| `plaintext`    | logs    |
| `logfmt`       | logs    |

**Error handling:** if the command exits non-zero, stdout is not parsed and no data is
emitted. stderr is always logged at WARN level regardless of exit code. Lines that fail
to parse are skipped with a warning; the rest of the output is still processed.

---

### Parser: graphite

Parses [Graphite line protocol](https://graphite.readthedocs.io/en/latest/feeding-carbon.html):

```
metric.path.here value unix_timestamp
```

All metrics become OTel `Gauge` (Graphite carries no type information).
Empty lines and `#` comment lines are silently skipped.

```yaml
graphite:
  separator: "_"
  templates:
    - "env.host.measurement.field*"
  default_tags:
    source: "my-script"
```

| Field          | Type              | Default | Description |
|----------------|-------------------|---------|-------------|
| `templates`    | list of strings   | —       | Path-to-metric mapping rules. **Required.** |
| `separator`    | string            | `_`     | Joins multiple `measurement` segments into one metric name |
| `default_tags` | map[string]string | `{}`    | Added to every metric as resource attributes |

#### Template syntax

Each dot-separated segment of the template maps to the corresponding segment of the
metric path:

| Template segment | Effect |
|-----------------|--------|
| `measurement`   | Contributes to the metric name (multiple segments joined with `separator`) |
| `field`         | Sets a data point attribute named `field` |
| `field*`        | Greedy — consumes this and all remaining path segments as the `field` attribute |
| `_`             | Skip this segment |
| any other word  | Used as a tag/attribute key; the path segment's value becomes the attribute value |

**Example:**

```
Template:    env.host.measurement.field*
Path:        production.web01.cpu.usage
Result:      metric name = "cpu"
             attributes  = {env="production", host="web01", field="usage"}

Template:    _.host.measurement.measurement
Path:        ignored.web01.http.requests
Result:      metric name = "http_requests"
             attributes  = {host="web01"}
```

If no template matches the path length, the first template is used as a fallback.
Templates are evaluated in order; put more specific ones first.

---

### Parser: prometheus

Parses [Prometheus text exposition format](https://prometheus.io/docs/instrumenting/exposition_formats/).
Uses `github.com/prometheus/common/expfmt` with legacy name validation.

```yaml
prometheus:
  infer_types: true
```

| Field         | Type | Default | Description |
|---------------|------|---------|-------------|
| `infer_types` | bool | `true`  | When true, counters → OTel Sum (monotonic, cumulative); `_total` suffixed untyped metrics → Sum. When false, everything becomes Gauge. |

**Type mapping:**

| Prometheus type | OTel type |
|-----------------|-----------|
| `gauge`         | Gauge |
| `counter`       | Sum (monotonic, cumulative) |
| `histogram`     | Histogram (cumulative) |
| `summary`       | Summary |
| `untyped`       | Gauge (or Sum if name ends `_total` and `infer_types=true`) |

---

### Parser: json\_metrics

Parses NDJSON (one object per line) or a JSON array (`[{...},{...}]`).
Each object becomes one metric data point. All metrics are Gauges.

```yaml
json_metrics:
  metric_name_field: "name"    # required
  value_field: "value"         # required — must be numeric
  timestamp_field: "ts"        # optional, defaults to now
  timestamp_unit: "s"          # s | ms | us | ns  (default: s)
  exclude_fields: []           # fields to omit from data point attributes
```

All fields not in `exclude_fields` (and not the name/value/timestamp fields) become
data point attributes. Objects with a missing or non-numeric `value_field` are skipped.

---

### Parser: json\_logs

Parses NDJSON or a JSON array. Each object becomes one log record.

```yaml
json_logs:
  body_field: "message"           # optional — omit to use whole object as body
  severity_text_field: "level"    # optional
  timestamp_field: "ts"           # optional, defaults to now
  timestamp_unit: "s"             # s | ms | us | ns  (default: s)
```

All fields not used for body/severity/timestamp become log record attributes.

**Severity mapping** (case-insensitive):

| Input | OTel severity |
|-------|--------------|
| `trace`, `trace2`–`trace4` | Trace |
| `debug`, `dbg` | Debug |
| `info`, `information` | Info |
| `warn`, `warning` | Warn |
| `error`, `err` | Error |
| `fatal`, `crit`, `critical` | Fatal |
| anything else | Unspecified |

---

### Parser: plaintext

Each stdout line becomes one log record, with optional named-group regex extraction.

```yaml
plaintext:
  regex: '^(?P<user>\S+)\s+(?P<tty>\S+)\s+(?P<body>.+)$'
  timestamp_layout: "2006-01-02T15:04:05Z07:00"   # Go time layout
  drop_non_matching: false
```

| Field               | Type   | Default | Description |
|---------------------|--------|---------|-------------|
| `regex`             | string | —       | Optional named-group regex. Groups become attributes. |
| `timestamp_layout`  | string | —       | Go time layout for the `timestamp` named group |
| `drop_non_matching` | bool   | `false` | Drop lines that don't match `regex`; if false, emit full line as body |

**Special named groups:** `body` → log body, `severity` → severity number + text,
`timestamp` → parsed with `timestamp_layout`. All other named groups become attributes.
Lines without a `body` group always use the full original line as the body.

---

### Parser: logfmt

Each line is parsed as [logfmt](https://brandur.org/logfmt) (`key=value` pairs).
Uses `github.com/go-logfmt/logfmt`.

```yaml
logfmt:
  body_key: "msg"                              # default: "msg"
  severity_key: "level"                        # default: "level"
  timestamp_key: "ts"                          # default: "ts"
  timestamp_layout: "2006-01-02T15:04:05Z07:00"
```

Default keys match `go.uber.org/zap` production encoder and `go-kit/log` output.
All other keys become log record attributes. Missing keys are silently ignored.

---

## Output Signal Routing

When a config has both metrics and logs scripts, add `exec` to both pipelines.
The collector creates two separate receiver instances — one per signal — and each
instance only runs scripts whose `output` matches that signal. Scripts are never
duplicated.

```yaml
service:
  pipelines:
    metrics:
      receivers: [exec]   # runs only scripts with output: metrics
      exporters: [...]
    logs:
      receivers: [exec]   # runs only scripts with output: logs
      exporters: [...]
```

---

## Telemetry Port Conflicts

By default, the OTel collector exposes its own operational metrics on
`:8888/metrics` (Prometheus pull). If that port is already in use, the
collector will fail to start. Two options:

**Disable internal metrics:**
```yaml
service:
  telemetry:
    metrics:
      level: none
```

**Use a custom reader on a different port:**
```yaml
service:
  telemetry:
    metrics:
      readers:
        - pull:
            exporter:
              prometheus:
                host: localhost
                port: 9090
```

---

## Internal Observability

When telemetry is enabled, the receiver reports its own operational health
under the scope `github.com/bantex01/execreceiver`:

| Metric | Type | Description |
|--------|------|-------------|
| `execreceiver.exec_errors_total` | Counter | Commands that exited non-zero |
| `execreceiver.parse_errors_total` | Counter | Parse failures |
| `execreceiver.exec_duration_seconds` | Histogram | Command wall-clock time (seconds) |

---

## Building a Collector

A ready-to-build custom collector lives in `cmd/otelcol-exec/`.

**Build with `go build` (no extra tooling required):**
```bash
go build -o bin/otelcol-exec ./cmd/otelcol-exec/
./bin/otelcol-exec --config cmd/otelcol-exec/otelcol-config.yaml
```

**Build with `ocb` (OpenTelemetry Collector Builder):**
```bash
# Install ocb if needed:
go install go.opentelemetry.io/collector/cmd/builder@latest

make collector   # runs ocb with cmd/otelcol-exec/builder-config.yaml
```

**Included components:**

| Type | Component |
|------|-----------|
| Receiver | `exec` (this project) |
| Processor | `batch`, `memory_limiter` |
| Exporter | `debug`, `otlp` |

See `cmd/otelcol-exec/otelcol-config.yaml` for a full example covering all six
parsers with inline comments.

---

## Development

**Prerequisites:** Go 1.25+

```bash
make build              # compile all packages
make test               # unit tests with race detector
make test-integration   # unit + integration tests (real scripts executed)
make lint               # golangci-lint
make tidy               # go mod tidy
```

**Running a quick end-to-end smoke test:**
```bash
go build -o bin/otelcol-exec ./cmd/otelcol-exec/
./bin/otelcol-exec --config /tmp/smoke.yaml
```

Where `/tmp/smoke.yaml` points at one of the scripts in `execreceiver/testdata/scripts/`.
