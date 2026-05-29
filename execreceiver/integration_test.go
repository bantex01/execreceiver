//go:build integration

package execreceiver

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/bantex01/execreceiver/execreceiver/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/consumer/consumertest"
)

// startAndShutdown starts the receiver, lets it complete at least one execution
// cycle (the runner always executes immediately on Start), then shuts down cleanly.
// Shutdown() waits for the runner goroutine to exit, so results are ready to assert.
func startAndShutdown(t *testing.T, r *execReceiver) {
	t.Helper()
	require.NoError(t, r.Start(context.Background(), componenttest.NewNopHost()))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	require.NoError(t, r.Shutdown(ctx))
}

// --- Metrics (Graphite) ---

func TestIntegration_Graphite_DataPointsReceived(t *testing.T) {
	sink := &consumertest.MetricsSink{}
	cfg := &Config{
		Scripts: []ScriptConfig{
			{
				Command:  filepath.Join("testdata", "scripts", "emit_graphite.sh"),
				Interval: time.Minute,
				Timeout:  10 * time.Second,
				Output:   OutputMetrics,
				Parser:   ParserGraphite,
				Graphite: &parser.GraphiteConfig{
					Templates: []string{"servers.host.measurement.field"},
					Separator: "_",
				},
			},
		},
	}

	r := newExecReceiver(nopSettings(), cfg, sink, nil)
	startAndShutdown(t, r)

	assert.Greater(t, sink.DataPointCount(), 0, "expected at least one metric data point")

	// Verify the three expected metric names from emit_graphite.sh.
	allMetrics := sink.AllMetrics()
	require.NotEmpty(t, allMetrics)

	metricNames := map[string]bool{}
	for _, m := range allMetrics {
		for i := 0; i < m.ResourceMetrics().Len(); i++ {
			rm := m.ResourceMetrics().At(i)
			for j := 0; j < rm.ScopeMetrics().Len(); j++ {
				sm := rm.ScopeMetrics().At(j)
				for k := 0; k < sm.Metrics().Len(); k++ {
					metricNames[sm.Metrics().At(k).Name()] = true
				}
			}
		}
	}

	assert.True(t, metricNames["cpu"], "expected metric named 'cpu'")
	assert.True(t, metricNames["memory"], "expected metric named 'memory'")
	assert.True(t, metricNames["disk"], "expected metric named 'disk'")
}

func TestIntegration_Graphite_HostAttribute(t *testing.T) {
	sink := &consumertest.MetricsSink{}
	cfg := &Config{
		Scripts: []ScriptConfig{
			{
				Command:  filepath.Join("testdata", "scripts", "emit_graphite.sh"),
				Interval: time.Minute,
				Timeout:  10 * time.Second,
				Output:   OutputMetrics,
				Parser:   ParserGraphite,
				Graphite: &parser.GraphiteConfig{
					Templates: []string{"servers.host.measurement.field"},
					Separator: "_",
				},
			},
		},
	}

	r := newExecReceiver(nopSettings(), cfg, sink, nil)
	startAndShutdown(t, r)

	require.Greater(t, sink.DataPointCount(), 0)

	// Every data point should have host=web01 extracted by the template.
	allMetrics := sink.AllMetrics()
	for _, m := range allMetrics {
		for i := 0; i < m.ResourceMetrics().Len(); i++ {
			rm := m.ResourceMetrics().At(i)
			for j := 0; j < rm.ScopeMetrics().Len(); j++ {
				sm := rm.ScopeMetrics().At(j)
				for k := 0; k < sm.Metrics().Len(); k++ {
					dps := sm.Metrics().At(k).Gauge().DataPoints()
					for d := 0; d < dps.Len(); d++ {
						v, ok := dps.At(d).Attributes().Get("host")
						assert.True(t, ok, "data point missing 'host' attribute")
						assert.Equal(t, "web01", v.Str())
					}
				}
			}
		}
	}
}

// --- Error handling ---

func TestIntegration_NonZeroExit_NoDataEmitted(t *testing.T) {
	sink := &consumertest.MetricsSink{}
	cfg := &Config{
		Scripts: []ScriptConfig{
			{
				Command:  filepath.Join("testdata", "scripts", "exit_nonzero.sh"),
				Interval: time.Minute,
				Timeout:  10 * time.Second,
				Output:   OutputMetrics,
				Parser:   ParserGraphite,
				Graphite: &parser.GraphiteConfig{
					Templates: []string{"measurement"},
					Separator: "_",
				},
			},
		},
	}

	r := newExecReceiver(nopSettings(), cfg, sink, nil)
	startAndShutdown(t, r)

	assert.Equal(t, 0, sink.DataPointCount(), "non-zero exit must not emit data")
}

func TestIntegration_EmptyStdout_NoDataEmitted(t *testing.T) {
	sink := &consumertest.MetricsSink{}
	cfg := &Config{
		Scripts: []ScriptConfig{
			{
				Command:  "/bin/echo",
				Args:     []string{"-n"},
				Interval: time.Minute,
				Timeout:  5 * time.Second,
				Output:   OutputMetrics,
				Parser:   ParserGraphite,
				Graphite: &parser.GraphiteConfig{
					Templates: []string{"measurement"},
					Separator: "_",
				},
			},
		},
	}

	r := newExecReceiver(nopSettings(), cfg, sink, nil)
	startAndShutdown(t, r)

	assert.Equal(t, 0, sink.DataPointCount(), "empty stdout must not emit data")
}

func TestIntegration_Timeout_ProcessKilled(t *testing.T) {
	sink := &consumertest.MetricsSink{}
	cfg := &Config{
		Scripts: []ScriptConfig{
			{
				Command:  filepath.Join("testdata", "scripts", "sleep_forever.sh"),
				Interval: 30 * time.Second,
				Timeout:  500 * time.Millisecond,
				Output:   OutputMetrics,
				Parser:   ParserGraphite,
				Graphite: &parser.GraphiteConfig{
					Templates: []string{"measurement"},
					Separator: "_",
				},
			},
		},
	}

	r := newExecReceiver(nopSettings(), cfg, sink, nil)

	start := time.Now()
	require.NoError(t, r.Start(context.Background(), componenttest.NewNopHost()))
	// Give the execute() call time to be killed by its timeout.
	time.Sleep(2 * time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	require.NoError(t, r.Shutdown(ctx))
	elapsed := time.Since(start)

	assert.Less(t, elapsed, 10*time.Second, "process should have been killed by timeout, not run to completion")
	assert.Equal(t, 0, sink.DataPointCount(), "timed-out script must not emit data")
}

// --- Logs (JSON) ---

func TestIntegration_JSONLogs_RecordsReceived(t *testing.T) {
	logsSink := &consumertest.LogsSink{}
	cfg := &Config{
		Scripts: []ScriptConfig{
			{
				Command:  filepath.Join("testdata", "scripts", "emit_json_logs.sh"),
				Interval: time.Minute,
				Timeout:  5 * time.Second,
				Output:   OutputLogs,
				Parser:   ParserJSONLogs,
				JSONLogs: &parser.JSONLogsConfig{
					BodyField:         "message",
					SeverityTextField: "level",
					TimestampField:    "ts",
					TimestampUnit:     "s",
				},
			},
		},
	}

	r := newExecReceiver(nopSettings(), cfg, nil, logsSink)
	startAndShutdown(t, r)

	assert.Greater(t, logsSink.LogRecordCount(), 0, "expected log records from emit_json_logs.sh")
}

// --- Prometheus ---

func TestIntegration_Prometheus_DataPointsReceived(t *testing.T) {
	sink := &consumertest.MetricsSink{}
	cfg := &Config{
		Scripts: []ScriptConfig{
			{
				Command:  filepath.Join("testdata", "scripts", "emit_prometheus.sh"),
				Interval: time.Minute,
				Timeout:  5 * time.Second,
				Output:   OutputMetrics,
				Parser:   ParserPrometheus,
				Prometheus: &parser.PrometheusConfig{
					InferTypes: true,
				},
			},
		},
	}

	r := newExecReceiver(nopSettings(), cfg, sink, nil)
	startAndShutdown(t, r)

	assert.Greater(t, sink.DataPointCount(), 0, "expected data points from emit_prometheus.sh")
}
