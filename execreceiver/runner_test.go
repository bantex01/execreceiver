package execreceiver

import (
	"context"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/bantex01/execreceiver/execreceiver/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.uber.org/zap"
)

func scriptPath(name string) string {
	return filepath.Join("testdata", "scripts", name)
}

func newTestGraphiteParser(t *testing.T, templates []string) parser.MetricsParser {
	t.Helper()
	p, err := parser.NewGraphiteParser(&parser.GraphiteConfig{
		Templates: templates,
		Separator: "_",
	}, zap.NewNop())
	require.NoError(t, err)
	return p
}

func newTestRunner(t *testing.T, cfg ScriptConfig, sink *consumertest.MetricsSink, templates []string) *scriptRunner {
	t.Helper()
	p := newTestGraphiteParser(t, templates)
	runner, err := newScriptRunner(cfg, zap.NewNop(), nopSettings(), sink, nil, p, nil)
	require.NoError(t, err)
	return runner
}

func TestRunner_EmptyStdout(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell scripts not supported on windows")
	}
	sink := &consumertest.MetricsSink{}
	cfg := ScriptConfig{
		Command:  "/bin/echo",
		Args:     []string{"-n"},
		Interval: time.Minute,
		Timeout:  5 * time.Second,
		Output:   OutputMetrics,
		Parser:   ParserGraphite,
	}
	r := newTestRunner(t, cfg, sink, []string{"measurement"})
	r.execute()
	assert.Equal(t, 0, sink.DataPointCount())
}

func TestRunner_NonZeroExit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell scripts not supported on windows")
	}
	sink := &consumertest.MetricsSink{}
	cfg := ScriptConfig{
		Command:  scriptPath("exit_nonzero.sh"),
		Interval: time.Minute,
		Timeout:  5 * time.Second,
		Output:   OutputMetrics,
		Parser:   ParserGraphite,
	}
	r := newTestRunner(t, cfg, sink, []string{"measurement"})
	r.execute()
	assert.Equal(t, 0, sink.DataPointCount())
}

func TestRunner_GraphiteOutput(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell scripts not supported on windows")
	}
	sink := &consumertest.MetricsSink{}
	cfg := ScriptConfig{
		Command:  scriptPath("emit_graphite.sh"),
		Interval: time.Minute,
		Timeout:  5 * time.Second,
		Output:   OutputMetrics,
		Parser:   ParserGraphite,
	}
	// Template matches "servers.host.measurement.field" (4 segments)
	r := newTestRunner(t, cfg, sink, []string{"servers.host.measurement.field"})
	r.execute()
	assert.Greater(t, sink.DataPointCount(), 0, "expected data points from emit_graphite.sh")
}

func TestRunner_Timeout(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell scripts not supported on windows")
	}
	sink := &consumertest.MetricsSink{}
	cfg := ScriptConfig{
		Command:  scriptPath("sleep_forever.sh"),
		Interval: 10 * time.Second,
		Timeout:  500 * time.Millisecond,
		Output:   OutputMetrics,
		Parser:   ParserGraphite,
	}
	r := newTestRunner(t, cfg, sink, []string{"measurement"})

	start := time.Now()
	r.execute()
	elapsed := time.Since(start)

	assert.Less(t, elapsed, 5*time.Second, "process should have been killed by timeout")
	assert.Equal(t, 0, sink.DataPointCount())
}

func TestRunner_StopDrainsGracefully(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell scripts not supported on windows")
	}
	sink := &consumertest.MetricsSink{}
	cfg := ScriptConfig{
		Command:  "/bin/echo",
		Args:     []string{"-n"},
		Interval: time.Minute,
		Timeout:  5 * time.Second,
		Output:   OutputMetrics,
		Parser:   ParserGraphite,
	}
	r := newTestRunner(t, cfg, sink, []string{"measurement"})
	r.start()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	r.stop(ctx)
}
