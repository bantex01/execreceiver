package execreceiver

import (
	"context"
	"testing"
	"time"

	"github.com/bantex01/execreceiver/execreceiver/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/consumer/consumertest"
)

func testMetricsConfig(command string) *Config {
	return &Config{
		Scripts: []ScriptConfig{
			{
				Command:  command,
				Interval: 60 * time.Second,
				Timeout:  10 * time.Second,
				Output:   OutputMetrics,
				Parser:   ParserGraphite,
				Graphite: &parser.GraphiteConfig{
					Templates: []string{"measurement.field"},
					Separator: "_",
				},
			},
		},
	}
}

func TestReceiver_StartShutdown_NoScriptsForSignal(t *testing.T) {
	// Logs receiver with only metrics scripts — should start with no runners.
	cfg := testMetricsConfig("/bin/echo")
	logsSink := &consumertest.LogsSink{}
	r := newExecReceiver(nopSettings(), cfg, nil, logsSink)
	require.NoError(t, r.Start(context.Background(), componenttest.NewNopHost()))
	assert.Empty(t, r.runners)
	require.NoError(t, r.Shutdown(context.Background()))
}

func TestReceiver_StartShutdown_WithMetricsScript(t *testing.T) {
	cfg := testMetricsConfig("/bin/echo")
	sink := &consumertest.MetricsSink{}
	r := newExecReceiver(nopSettings(), cfg, sink, nil)
	require.NoError(t, r.Start(context.Background(), componenttest.NewNopHost()))
	assert.Len(t, r.runners, 1)
	require.NoError(t, r.Shutdown(context.Background()))
}

func TestReceiver_Start_UnknownParser(t *testing.T) {
	cfg := &Config{
		Scripts: []ScriptConfig{
			{
				Command:  "/bin/echo",
				Interval: 60 * time.Second,
				Timeout:  10 * time.Second,
				Output:   OutputMetrics,
				Parser:   "notreal",
			},
		},
	}
	sink := &consumertest.MetricsSink{}
	r := newExecReceiver(nopSettings(), cfg, sink, nil)
	err := r.Start(context.Background(), componenttest.NewNopHost())
	assert.ErrorContains(t, err, "unknown parser")
}
