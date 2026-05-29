package parser

import (
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.uber.org/zap"
)

func newTestParser(t *testing.T, cfg *GraphiteConfig) *GraphiteParser {
	t.Helper()
	p, err := NewGraphiteParser(cfg, zap.NewNop())
	require.NoError(t, err)
	return p
}

func defaultCfg() *GraphiteConfig {
	return &GraphiteConfig{
		Templates: []string{"env.host.measurement.field*"},
		Separator: "_",
	}
}

func TestNewGraphiteParser_NilConfig(t *testing.T) {
	_, err := NewGraphiteParser(nil, zap.NewNop())
	assert.ErrorContains(t, err, "graphite config is required")
}

func TestNewGraphiteParser_DefaultSeparator(t *testing.T) {
	p, err := NewGraphiteParser(&GraphiteConfig{Templates: []string{"measurement"}}, zap.NewNop())
	require.NoError(t, err)
	assert.Equal(t, "_", p.cfg.Separator)
}

func TestParseMetrics_EmptyInput(t *testing.T) {
	p := newTestParser(t, defaultCfg())
	m, err := p.ParseMetrics([]byte{})
	require.NoError(t, err)
	assert.Equal(t, 0, m.ResourceMetrics().At(0).ScopeMetrics().At(0).Metrics().Len())
}

func TestParseMetrics_CommentAndEmptyLines(t *testing.T) {
	p := newTestParser(t, defaultCfg())
	input := []byte("# comment\n\n   \n")
	m, err := p.ParseMetrics(input)
	require.NoError(t, err)
	assert.Equal(t, 0, m.ResourceMetrics().At(0).ScopeMetrics().At(0).Metrics().Len())
}

func TestParseMetrics_ValidLines(t *testing.T) {
	cfg := &GraphiteConfig{
		Templates: []string{"env.host.measurement.field*"},
		Separator: "_",
		DefaultTags: map[string]string{
			"source": "test",
		},
	}
	p := newTestParser(t, cfg)

	ts := time.Now().Unix()
	input := []byte("production.web01.cpu.usage 0.72 " + itoa(ts) + "\n" +
		"production.web01.memory.used_bytes 1073741824 " + itoa(ts) + "\n")

	m, err := p.ParseMetrics(input)
	require.NoError(t, err)

	rm := m.ResourceMetrics().At(0)
	// DefaultTags go to resource attributes
	v, ok := rm.Resource().Attributes().Get("source")
	assert.True(t, ok)
	assert.Equal(t, "test", v.Str())

	sm := rm.ScopeMetrics().At(0)
	assert.Equal(t, ScopeName, sm.Scope().Name())
	assert.Equal(t, 2, sm.Metrics().Len())
}

func TestParseMetrics_MultipleDataPointsSameMetric(t *testing.T) {
	cfg := &GraphiteConfig{
		Templates: []string{"measurement.field"},
		Separator: "_",
	}
	p := newTestParser(t, cfg)

	ts := time.Now().Unix()
	input := []byte(
		"cpu.user 0.1 " + itoa(ts) + "\n" +
			"cpu.system 0.2 " + itoa(ts) + "\n",
	)

	m, err := p.ParseMetrics(input)
	require.NoError(t, err)

	sm := m.ResourceMetrics().At(0).ScopeMetrics().At(0)
	// "cpu.user" and "cpu.system" both have measurement="cpu" but different fields,
	// so they produce different metric names? No: measurement="cpu", field="user" and field="system"
	// metric name is just "cpu" for both, so they group together.
	assert.Equal(t, 1, sm.Metrics().Len())
	assert.Equal(t, "cpu", sm.Metrics().At(0).Name())
	assert.Equal(t, 2, sm.Metrics().At(0).Gauge().DataPoints().Len())
}

func TestParseMetrics_InvalidLines_SkippedWithPartialResult(t *testing.T) {
	p := newTestParser(t, defaultCfg())
	ts := time.Now().Unix()
	input := []byte(
		"production.web01.cpu.usage 0.72 " + itoa(ts) + "\n" +
			"bad line\n" +
			"production.web01.memory.used not_a_number " + itoa(ts) + "\n",
	)

	m, err := p.ParseMetrics(input)
	require.NoError(t, err) // partial result, no error
	sm := m.ResourceMetrics().At(0).ScopeMetrics().At(0)
	assert.Equal(t, 1, sm.Metrics().Len()) // only cpu.usage parsed
}

func TestParseMetrics_TimestampSet(t *testing.T) {
	p := newTestParser(t, &GraphiteConfig{
		Templates: []string{"measurement"},
		Separator: "_",
	})
	ts := int64(1716900000)
	input := []byte("cpu 0.5 1716900000\n")
	m, err := p.ParseMetrics(input)
	require.NoError(t, err)

	dp := m.ResourceMetrics().At(0).ScopeMetrics().At(0).Metrics().At(0).Gauge().DataPoints().At(0)
	expected := int64(ts) * int64(time.Second)
	assert.Equal(t, expected, int64(dp.Timestamp()))
}

func TestParseMetrics_GaugeType(t *testing.T) {
	p := newTestParser(t, defaultCfg())
	ts := time.Now().Unix()
	input := []byte("prod.host.cpu.usage 1.0 " + itoa(ts) + "\n")
	m, err := p.ParseMetrics(input)
	require.NoError(t, err)

	metric := m.ResourceMetrics().At(0).ScopeMetrics().At(0).Metrics().At(0)
	assert.Equal(t, pmetric.MetricTypeGauge, metric.Type())
}

func TestApplyTemplate_TagExtraction(t *testing.T) {
	p := newTestParser(t, &GraphiteConfig{
		Templates: []string{"env.host.measurement.field*"},
		Separator: "_",
	})
	pathSegs := []string{"production", "web01", "cpu", "usage"}
	tmpl := p.findTemplate(pathSegs)
	name, attrs := p.applyTemplate(pathSegs, tmpl)
	assert.Equal(t, "cpu", name)
	assert.Equal(t, "production", attrs["env"])
	assert.Equal(t, "web01", attrs["host"])
	assert.Equal(t, "usage", attrs["field"])
}

func TestApplyTemplate_SkipSegment(t *testing.T) {
	p := newTestParser(t, &GraphiteConfig{
		Templates: []string{"_.host.measurement"},
		Separator: "_",
	})
	pathSegs := []string{"ignored", "web01", "cpu"}
	tmpl := p.findTemplate(pathSegs)
	name, attrs := p.applyTemplate(pathSegs, tmpl)
	assert.Equal(t, "cpu", name)
	assert.Equal(t, "web01", attrs["host"])
	_, hasIgnored := attrs["_"]
	assert.False(t, hasIgnored)
}

func TestApplyTemplate_MultiMeasurement(t *testing.T) {
	p := newTestParser(t, &GraphiteConfig{
		Templates: []string{"measurement.measurement.field"},
		Separator: "_",
	})
	pathSegs := []string{"http", "requests", "total"}
	tmpl := p.findTemplate(pathSegs)
	name, _ := p.applyTemplate(pathSegs, tmpl)
	assert.Equal(t, "http_requests", name)
}

func TestFindTemplate_ExactLengthPreferred(t *testing.T) {
	p := newTestParser(t, &GraphiteConfig{
		Templates: []string{
			"env.host.measurement.field*",
			"measurement.field",
		},
		Separator: "_",
	})
	// 2-segment path should match the second template
	tmpl := p.findTemplate([]string{"cpu", "user"})
	assert.Equal(t, "measurement.field", tmpl)
}

func TestFindTemplate_GreedyFallback(t *testing.T) {
	p := newTestParser(t, &GraphiteConfig{
		Templates: []string{"env.host.measurement.field*"},
		Separator: "_",
	})
	// 5-segment path: field* consumes extra segments
	tmpl := p.findTemplate([]string{"prod", "host1", "cpu", "user", "nice"})
	assert.Equal(t, "env.host.measurement.field*", tmpl)
}

func TestParseMetrics_FloatValue(t *testing.T) {
	p := newTestParser(t, &GraphiteConfig{
		Templates: []string{"measurement"},
		Separator: "_",
	})
	m, err := p.ParseMetrics([]byte("temp 98.6 1716900000\n"))
	require.NoError(t, err)
	dp := m.ResourceMetrics().At(0).ScopeMetrics().At(0).Metrics().At(0).Gauge().DataPoints().At(0)
	assert.InDelta(t, 98.6, dp.DoubleValue(), 0.001)
}

func itoa(i int64) string {
	return strconv.FormatInt(i, 10)
}
