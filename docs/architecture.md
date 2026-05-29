# execreceiver — Architecture & Design Notes

These notes explain the major design decisions, component interactions, and non-obvious
logic in the codebase. They are intended for contributors and maintainers, not end users.

---

## Table of Contents

1. [High-Level Architecture](#1-high-level-architecture)
2. [Package Layout](#2-package-layout)
3. [Factory Pattern and Consumer Routing](#3-factory-pattern-and-consumer-routing)
4. [Execution Loop and Goroutine Lifecycle](#4-execution-loop-and-goroutine-lifecycle)
5. [Process Management and Platform-Specific Kill](#5-process-management-and-platform-specific-kill)
6. [OTel pdata Construction](#6-otel-pdata-construction)
7. [Graphite Template Engine](#7-graphite-template-engine)
8. [Internal Observability](#8-internal-observability)
9. [Config Validation](#9-config-validation)
10. [Dependency Notes](#10-dependency-notes)
11. [Phase 2 Parser Details](#11-phase-2-parser-details)
12. [Phase 3 — Custom Collector Binary and Integration Tests](#12-phase-3--custom-collector-binary-and-integration-tests)

---

## 1. High-Level Architecture

```
OTel Collector pipeline
        │
        ▼
  execReceiver.Start()
        │
        ├─ scriptRunner [script 1, output=metrics]
        │       │
        │       ├── exec.CommandContext (ticker + timeout)
        │       ├── stdout → GraphiteParser → pmetric.Metrics
        │       └── consumer.Metrics.ConsumeMetrics()
        │
        └─ scriptRunner [script 2, output=logs]
                │
                ├── exec.CommandContext (ticker + timeout)
                ├── stdout → LogsParser → plog.Logs
                └── consumer.Logs.ConsumeLogs()
```

Each configured script gets its own `scriptRunner` goroutine. Runners are independent —
they don't share thread pools, queues, or state. One slow or failing script cannot block
another.

---

## 2. Package Layout

```
execreceiver/
├── config.go               # Config structs + Validate()
├── factory.go              # component.Factory, NewFactory()
├── receiver.go             # execReceiver struct, Start/Shutdown
├── runner.go               # per-script execution loop
├── runner_unix.go          # process group kill (linux + darwin)
├── runner_windows.go       # fallback single-process kill
├── internal/
│   └── metadata/
│       └── generated_status.go   # component type + stability constants
└── parser/
    ├── parser.go           # MetricsParser + LogsParser interfaces, all config types
    ├── graphite.go         # graphite line protocol parser
    └── graphite_test.go
```

**Why are parser config types in the `parser` package?**

The natural place for `GraphiteConfig` would be `config.go` in the root package.
However, if parser implementations live in the `parser/` subpackage and need their own
config types, putting those types in the root package would create a circular import
(`parser` → root → `parser`). The solution is to define all parser config types in
`parser/parser.go` and have `config.go` import from `parser`. This gives a clean
one-directional dependency: `execreceiver` → `execreceiver/parser`.

---

## 3. Factory Pattern and Consumer Routing

The OTel collector factory system creates a separate receiver instance per pipeline
signal. If the collector config wires `exec` into both a metrics pipeline and a logs
pipeline, `createMetricsReceiver` and `createLogsReceiver` are each called once,
producing two `execReceiver` instances.

**Key design decision:** each instance only runs scripts whose `output` matches its
consumer type. This means:

- The metrics receiver instance skips scripts with `output: logs`
- The logs receiver instance skips scripts with `output: metrics`
- Each script executes exactly once, in exactly one instance

This avoids the shared-instance complexity (coordinating two consumers on one struct)
while ensuring no script runs twice. The trade-off is that if only one pipeline is
configured, scripts targeting the other signal are silently not started — this is
intentional and documented behaviour.

```go
// factory.go
func createMetricsReceiver(..., next consumer.Metrics) (receiver.Metrics, error) {
    return newExecReceiver(set, cfg, next, nil), nil  // lConsumer=nil
}

func createLogsReceiver(..., next consumer.Logs) (receiver.Logs, error) {
    return newExecReceiver(set, cfg, nil, next), nil  // mConsumer=nil
}

// receiver.go — in Start():
if sc.Output == OutputMetrics && r.mConsumer == nil {
    continue  // this instance has no metrics pipeline, skip
}
```

---

## 4. Execution Loop and Goroutine Lifecycle

Each `scriptRunner` runs a single goroutine:

```
start()
  │
  └── go loop()
           │
           ├── execute()          ← runs immediately on start (no initial wait)
           │
           └── for {
                 select {
                   case <-ticker.C: execute()
                   case <-stopCh:   return
                 }
               }
```

**Why run immediately on start?**
Waiting for the first tick means up to `interval` seconds of missing data after
(re)start. Immediate execution means the first data point is collected as soon as the
collector is up.

**Shutdown flow:**

```go
func (r *scriptRunner) stop(ctx context.Context) {
    close(r.stopCh)        // signals the loop to exit after current execute() completes
    // wait with a deadline:
    select {
    case <-done:           // goroutine exited cleanly
    case <-ctx.Done():     // collector shutdown deadline exceeded — log and return
    }
}
```

`Shutdown(ctx)` on the receiver calls `stop(ctx)` on every runner sequentially. The
collector passes a deadline context (typically 5s), so slow scripts are not waited on
forever.

---

## 5. Process Management and Platform-Specific Kill

**The problem:** `exec.CommandContext` cancels by calling `cmd.Process.Kill()`, which
sends SIGKILL only to the immediate child process (e.g., bash). If that process has
spawned children (e.g., `sleep 300`), those children inherit the stdout/stderr pipe
file descriptors. With the parent dead but children alive, `cmd.Wait()` blocks
indefinitely waiting for the pipe to close.

**The solution:** put the child in its own process group, then kill the entire group.

```go
// runner_unix.go
func configureCmd(cmd *exec.Cmd) {
    // Place child (and any grandchildren it spawns) in a new process group.
    cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

    // Override the context-cancel function so that cancellation kills the group,
    // not just the shell.
    cmd.Cancel = func() error {
        return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
        // Negative PID = kill the process group with that PGID.
    }
}
```

`cmd.Cancel` is a field on `exec.Cmd` (added in Go 1.20) that replaces the default
cancel behaviour when the command's context is done. Setting it before `cmd.Start()`
is safe because it's a closure over `cmd`, and `cmd.Process` is populated by `Start()`.

`killProcess()` is called additionally after `cmd.Run()` returns with an error, as a
belt-and-suspenders measure for any edge cases where the cancel didn't fully clean up.

**Build tags:**

| File                  | Tag       | Platforms             |
|-----------------------|-----------|-----------------------|
| `runner_unix.go`      | `unix`    | Linux, macOS, BSDs    |
| `runner_windows.go`   | `windows` | Windows (no pgid support) |

The Linux production target and macOS development target both use the same unix
implementation. Windows gets a best-effort single-process kill.

---

## 6. OTel pdata Construction

The OTel in-memory data model (`pdata`) has a strict hierarchy that must be constructed
in order. For metrics:

```
pmetric.Metrics
  └── ResourceMetrics          (one per unique resource/script)
        ├── Resource            (resource attributes: service.name, env tags, etc.)
        └── ScopeMetrics
              ├── Scope         (instrumentation scope: name = module path)
              └── Metrics[]
                    ├── Metric  (name, description, unit, type)
                    └── Gauge / Sum / Histogram
                          └── DataPoints[]
                                ├── Timestamp
                                ├── Value (double or int)
                                └── Attributes (data point labels)
```

**Key rules followed in the graphite parser:**

1. `AppendEmpty()` must be called before accessing the new element — pdata slices do
   not auto-grow.
2. Timestamps use `pcommon.NewTimestampFromTime(t)` which converts to nanoseconds since
   Unix epoch (the OTel timestamp unit).
3. Graphite values are always `float64` — `dp.SetDoubleValue()` is used throughout.
4. Multiple data points for the same metric name within one execution are grouped under
   one `pmetric.Metric` entry (tracked via `metricIdx` map). This matches OTel semantics
   where a metric is a named series, not a single point.
5. Resource attributes (DefaultTags) go on the `Resource`, not on data points. Data
   point attributes (template-extracted tags like `host`, `env`) go on `DataPoints`.

**Scope name:** `"github.com/bantex01/execreceiver"` — the Go module path, following
OTel contrib conventions for the instrumentation scope name.

---

## 7. Graphite Template Engine

The template engine maps a dot-notation metric path to an OTel metric name and a set
of attributes. It is intentionally simple — a direct implementation of the subset of
Telegraf's template syntax needed for real-world graphite adapters.

**Matching algorithm:**

```
Input: path "production.web01.cpu.usage"
       templates: ["env.host.measurement.field*", "measurement.field"]

1. Split path → ["production", "web01", "cpu", "usage"]  (len=4)

2. For each template, check if it matches the path length:
   - "env.host.measurement.field*": split → 4 segs, last is "field*" (greedy)
     greedy match requires pathLen >= tmplLen: 4 >= 4 → MATCH (use this one)
   - (stop at first match)

3. Apply template segment by segment:
   seg[0]: tmpl="env"         → tag: env="production"
   seg[1]: tmpl="host"        → tag: host="web01"
   seg[2]: tmpl="measurement" → measurement: ["cpu"]
   seg[3]: tmpl="field*"      → field: "usage" (greedy, consumes remaining)

4. Result:
   metricName = "cpu"
   attrs = {env: "production", host: "web01", field: "usage"}
```

**Template selection priority:**
1. First template where path length equals template length (exact match, non-greedy)
2. First template where path length >= template length and last segment is `field*`
3. First template as fallback (no match found)

This means templates should be ordered from most specific to least specific — the same
convention Telegraf uses.

**The `goto done` pattern:**

The `applyTemplate` function uses a labelled `goto done` to break out of the segment
loop when a `field*` (greedy) segment is reached. This is cleaner than a boolean flag
or nested loop, and the label clearly signals "consumed all remaining segments".

---

## 8. Internal Observability

The runner creates OTel SDK instruments against the collector's own meter provider
(from `receiver.Settings.MeterProvider`). This means the receiver's operational
metrics appear in the collector's own telemetry output — no separate scrape endpoint
needed.

```go
meter := set.MeterProvider.Meter("github.com/bantex01/execreceiver")
execErrors, _ := meter.Int64Counter("execreceiver.exec_errors_total", ...)
```

Errors from instrument creation are intentionally discarded (`_`). The OTel SDK
guarantees a no-op instrument on failure, so metric recording calls on a failed
instrument are safe no-ops. Panicking or returning errors on telemetry setup would be
worse than silently degrading observability.

**Instruments created per runner instance** (not shared across runners):

This means each runner independently tracks its own errors. If you have three scripts,
you get three sets of counter increments, all attributed to the same metric name but
distinguishable by the `command` attribute (future work — currently the command
attribute is not yet added to the `Add()` calls; it is tracked as a planned enhancement).

---

## 9. Config Validation

`Config.Validate()` is called by the collector framework before `Start()`. Validation
rules are layered:

1. **Presence**: at least one script
2. **Per-script structural**: command non-empty, interval > 0, timeout > 0
3. **Relational**: timeout < interval (prevents a script from always being mid-execution
   when the next tick fires)
4. **Enum validity**: output and parser must be known values
5. **Cross-field compatibility**: output=metrics requires a metrics-capable parser;
   output=logs requires a logs-capable parser
6. **Parser-specific requirements**: graphite parser requires a graphite config block

Validation errors include the script index (`scripts[2]: timeout must be < interval`)
to help users locate the problem in multi-script configs.

Default values are applied in `createDefaultConfig()` (called by the factory), not in
`Validate()`. This keeps validation purely declarative — it checks what's there, doesn't
modify it.

---

## 10. Dependency Notes

| Dependency | Version | Why |
|------------|---------|-----|
| `go.opentelemetry.io/collector/*` | v1.59.0 / v0.153.0 | All collector packages pinned to same release to avoid interface mismatches |
| `go.opentelemetry.io/otel/metric` | v1.43.0 | OTel SDK metric API for internal instrumentation |
| `github.com/prometheus/common/expfmt` | v0.67.5 | Prometheus text format parsing (Phase 2) |
| `github.com/go-logfmt/logfmt` | v0.6.1 | logfmt parsing (Phase 2) |
| `go.uber.org/zap` | v1.28.0 | Structured logging — provided by the collector, not imported independently |
| `github.com/stretchr/testify` | v1.11.1 | Test assertions |

**Go version:** 1.25 (required by OTel collector v1.59.0)

**Why not go 1.21 (as originally specced)?**
OTel collector v1.59.0 requires go 1.25. Using an older collector version would mean
missing bug fixes and API improvements. The spec's `go 1.21` reflected the minimum at
time of writing; the actual toolchain version is driven by the collector dependency.

---

## 11. Phase 2 Parser Details

### Prometheus parser — expfmt validation scheme

`github.com/prometheus/common/expfmt` v0.67+ changed `TextParser` to require an
explicit name validation scheme. The zero-value `TextParser{}` has `scheme = 0`
(UnsetValidation), which panics at runtime. The fix is to use `NewTextParser`:

```go
tp := expfmt.NewTextParser(model.LegacyValidation)
```

`LegacyValidation` enforces traditional Prometheus metric naming rules
(`[a-zA-Z_:][a-zA-Z0-9_:]*`). `UTF8Validation` is also available for OpenMetrics
format. We use Legacy because the Prometheus text format (not OpenMetrics) is the
primary use case here.

### Prometheus histogram bucket conversion

Prometheus text format stores histogram buckets as **cumulative** counts
(`bucket{le="X"}` = total observations with value ≤ X). OTel's
`ExplicitBucketHistogramDataPoint` stores **per-range** counts (count of observations
in the range `(prev_bound, current_bound]`).

Conversion:
```
Prometheus: [100, 150, 200]  (cumulative, le=[0.1, 0.5, +Inf])
OTel:       [100,  50,  50]  (per-range:  ≤0.1, 0.1–0.5, >0.5)
```

The `+Inf` bucket is not stored as an explicit bound; instead, the last `BucketCounts`
entry is `totalCount - lastExplicitCumulativeCount`.

### JSON format auto-detection

Both `json_metrics` and `json_logs` parsers handle two input shapes — NDJSON (one
object per line) and a JSON array. Detection is a single byte check on the trimmed
input:

```go
if trimmed[0] == '[' {
    // JSON array
} else {
    // NDJSON: scan line by line
}
```

This is intentionally simple. Multi-line JSON objects within NDJSON are not supported
(each line must be a complete JSON object), which is the standard NDJSON contract.

### Shared severity mapping

`parseSeverity()` in `helpers.go` is used by `json_logs`, `plaintext`, and `logfmt`.
All three parsers handle severity as a case-insensitive string. Unrecognised strings
map to `SeverityNumberUnspecified` (not an error) — partial data is preferable to
dropped records.

### Plaintext regex — special group names

The plaintext parser compiles the regex at construction time (not per-line). Named
groups with special meanings (`body`, `severity`, `timestamp`) are handled first; all
other named groups become log record attributes. Lines without a `body` group fall back
to using the full original line as the body, ensuring no data is silently lost.

### Logfmt default keys

The logfmt parser applies opinionated defaults (`msg`, `level`, `ts`) that match the
output of `go.uber.org/zap`'s production encoder and `github.com/go-kit/log`. These
can be overridden in config. The key-based approach means the parser is tolerant of
records that are missing some keys — a record without a `level` key simply gets
`SeverityNumberUnspecified`, which is correct.

---

---

## 12. Phase 3 — Custom Collector Binary and Integration Tests

### Custom collector binary (`cmd/otelcol-exec/main.go`)

The binary is built using the standard `otelcol` framework rather than being
generated by `ocb`, which means it can be compiled with a plain `go build`. The
`builder-config.yaml` is also provided for use with `ocb` when an automated
distribution build is needed.

The `components()` function uses the generic `otelcol.MakeFactoryMap[T]` helper
(introduced in v0.153.0) to register factories type-safely. A wrong factory type
is a compile error, not a runtime panic:

```go
factories.Receivers, err = otelcol.MakeFactoryMap[receiver.Factory](
    execreceiver.NewFactory(),
)
```

**Three non-obvious requirements in v1.59.0:**

1. **`Factories.Telemetry` must not be nil.** A new required field in v0.153.0.
   Use `otelconftelemetry.NewFactory()` from
   `go.opentelemetry.io/collector/service/telemetry/otelconftelemetry`:
   ```go
   factories.Telemetry = otelconftelemetry.NewFactory()
   ```

2. **`ConfigProviderSettings.ResolverSettings.ProviderFactories` must not be empty.**
   Without explicit provider factories, the `--config` flag cannot be resolved and
   the collector panics with "at least one Provider must be supplied". Register the
   standard providers:
   ```go
   ConfigProviderSettings: otelcol.ConfigProviderSettings{
       ResolverSettings: confmap.ResolverSettings{
           ProviderFactories: []confmap.ProviderFactory{
               fileprovider.NewFactory(),   // file://path or bare path
               envprovider.NewFactory(),    // env://VAR_NAME
               yamlprovider.NewFactory(),   // yaml://inline-yaml
           },
           DefaultScheme: "file",
       },
   },
   ```

3. **`service.telemetry.metrics.address` is removed.** The v0.3.0 telemetry config
   format replaced the old `address` field with an OTel SDK-style readers list. To
   disable the internal Prometheus endpoint (e.g., if port 8888 is in use):
   ```yaml
   service:
     telemetry:
       metrics:
         level: none
   ```
   To bind a different port, use the `readers` structure — see the example config.

### Integration test design

Integration tests live in `execreceiver/integration_test.go` with build tag
`//go:build integration`. They are in the same package (`execreceiver`) as the
receiver, giving access to internals like `newExecReceiver` and `nopSettings()`.

**Key pattern — guaranteed first execution:**

```go
func startAndShutdown(t *testing.T, r *execReceiver) {
    r.Start(ctx, host)       // goroutine starts, execute() runs immediately
    r.Shutdown(ctx)          // waits for goroutine to exit via wg.Wait()
    // results are now safe to assert
}
```

Because the runner always calls `execute()` before entering the ticker loop,
and `Shutdown()` blocks until the goroutine finishes, there is no race between
script execution and result assertion. No `time.Sleep` is needed for the fast
tests. The timeout test uses a `2s` sleep to let the 500ms timeout fire and the
process be killed before Shutdown is called.

**What the integration tests verify:**

| Test | Script | Asserts |
|------|---------|---------|
| `Graphite_DataPointsReceived` | `emit_graphite.sh` | >0 data points, metric names cpu/memory/disk |
| `Graphite_HostAttribute` | `emit_graphite.sh` | host=web01 on every data point |
| `NonZeroExit_NoDataEmitted` | `exit_nonzero.sh` | 0 data points |
| `EmptyStdout_NoDataEmitted` | `/bin/echo -n` | 0 data points |
| `Timeout_ProcessKilled` | `sleep_forever.sh` (0.5s timeout) | killed in <10s, 0 data points |
| `JSONLogs_RecordsReceived` | `emit_json_logs.sh` | >0 log records |
| `Prometheus_DataPointsReceived` | `emit_prometheus.sh` | >0 data points |

### Running integration tests vs unit tests

```bash
make test               # unit tests only (no build tag)
make test-integration   # unit + integration tests
```

The separation allows CI to run unit tests quickly and integration tests in a
longer-running job that has a real shell environment available.

---

*Last updated: Phase 3 complete (collector binary + integration tests)*

---

*Last updated: Phase 1 complete (core receiver + graphite parser)*
