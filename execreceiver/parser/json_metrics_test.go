package parser

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func newJSONMetricsParser(t *testing.T, cfg *JSONMetricsConfig) *JSONMetricsParser {
	t.Helper()
	p, err := NewJSONMetricsParser(cfg, zap.NewNop())
	require.NoError(t, err)
	return p
}

func defaultJSONMetricsCfg() *JSONMetricsConfig {
	return &JSONMetricsConfig{
		MetricNameField: "name",
		ValueField:      "value",
		TimestampField:  "ts",
		TimestampUnit:   "s",
	}
}

func TestJSONMetricsParser_NilConfig(t *testing.T) {
	_, err := NewJSONMetricsParser(nil, zap.NewNop())
	assert.ErrorContains(t, err, "json_metrics config is required")
}

func TestJSONMetricsParser_MissingNameField(t *testing.T) {
	_, err := NewJSONMetricsParser(&JSONMetricsConfig{ValueField: "value"}, zap.NewNop())
	assert.ErrorContains(t, err, "metric_name_field")
}

func TestJSONMetricsParser_MissingValueField(t *testing.T) {
	_, err := NewJSONMetricsParser(&JSONMetricsConfig{MetricNameField: "name"}, zap.NewNop())
	assert.ErrorContains(t, err, "value_field")
}

func TestJSONMetricsParser_EmptyInput(t *testing.T) {
	p := newJSONMetricsParser(t, defaultJSONMetricsCfg())
	m, err := p.ParseMetrics([]byte{})
	require.NoError(t, err)
	assert.Equal(t, 0, m.ResourceMetrics().Len())
}

func TestJSONMetricsParser_NDJSON(t *testing.T) {
	p := newJSONMetricsParser(t, defaultJSONMetricsCfg())
	ts := time.Now().Unix()
	input := []byte(fmt.Sprintf(
		`{"name":"queue.depth","value":42,"ts":%d,"queue":"payments"}`+"\n"+
			`{"name":"queue.latency_ms","value":12.5,"ts":%d,"queue":"payments"}`,
		ts, ts,
	))
	m, err := p.ParseMetrics(input)
	require.NoError(t, err)

	sm := m.ResourceMetrics().At(0).ScopeMetrics().At(0)
	assert.Equal(t, 2, sm.Metrics().Len())

	m0 := sm.Metrics().At(0)
	assert.Equal(t, "queue.depth", m0.Name())
	dp0 := m0.Gauge().DataPoints().At(0)
	assert.InDelta(t, 42.0, dp0.DoubleValue(), 0.01)
	v, ok := dp0.Attributes().Get("queue")
	assert.True(t, ok)
	assert.Equal(t, "payments", v.Str())
}

func TestJSONMetricsParser_ArrayFormat(t *testing.T) {
	p := newJSONMetricsParser(t, defaultJSONMetricsCfg())
	ts := time.Now().Unix()
	input := []byte(fmt.Sprintf(
		`[{"name":"cpu","value":0.72,"ts":%d},{"name":"mem","value":1024,"ts":%d}]`,
		ts, ts,
	))
	m, err := p.ParseMetrics(input)
	require.NoError(t, err)

	sm := m.ResourceMetrics().At(0).ScopeMetrics().At(0)
	assert.Equal(t, 2, sm.Metrics().Len())
}

func TestJSONMetricsParser_GroupsSameMetricName(t *testing.T) {
	p := newJSONMetricsParser(t, defaultJSONMetricsCfg())
	ts := time.Now().Unix()
	input := []byte(fmt.Sprintf(
		`{"name":"cpu","value":0.1,"ts":%d}`+"\n"+
			`{"name":"cpu","value":0.2,"ts":%d}`,
		ts, ts,
	))
	m, err := p.ParseMetrics(input)
	require.NoError(t, err)

	sm := m.ResourceMetrics().At(0).ScopeMetrics().At(0)
	assert.Equal(t, 1, sm.Metrics().Len())
	assert.Equal(t, 2, sm.Metrics().At(0).Gauge().DataPoints().Len())
}

func TestJSONMetricsParser_ExcludeFields(t *testing.T) {
	cfg := &JSONMetricsConfig{
		MetricNameField: "name",
		ValueField:      "value",
		TimestampField:  "ts",
		ExcludeFields:   []string{"internal_id"},
	}
	p := newJSONMetricsParser(t, cfg)
	ts := time.Now().Unix()
	input := []byte(fmt.Sprintf(
		`{"name":"cpu","value":0.5,"ts":%d,"internal_id":"abc","host":"web01"}`,
		ts,
	))
	m, err := p.ParseMetrics(input)
	require.NoError(t, err)

	dp := m.ResourceMetrics().At(0).ScopeMetrics().At(0).Metrics().At(0).Gauge().DataPoints().At(0)
	_, hasInternal := dp.Attributes().Get("internal_id")
	assert.False(t, hasInternal, "excluded field should not appear as attribute")
	_, hasHost := dp.Attributes().Get("host")
	assert.True(t, hasHost, "non-excluded field should appear as attribute")
}

func TestJSONMetricsParser_NonNumericValue_Skipped(t *testing.T) {
	p := newJSONMetricsParser(t, defaultJSONMetricsCfg())
	input := []byte(`{"name":"cpu","value":"not_a_number","ts":1716900000}`)
	m, err := p.ParseMetrics(input)
	require.NoError(t, err)
	assert.Equal(t, 0, m.ResourceMetrics().At(0).ScopeMetrics().At(0).Metrics().Len())
}

func TestJSONMetricsParser_TimestampUnits(t *testing.T) {
	for _, tc := range []struct {
		unit  string
		value float64
	}{
		{"s", 1716900000},
		{"ms", 1716900000000},
		{"us", 1716900000000000},
		{"ns", 1716900000000000000},
	} {
		t.Run(tc.unit, func(t *testing.T) {
			cfg := &JSONMetricsConfig{
				MetricNameField: "name",
				ValueField:      "value",
				TimestampField:  "ts",
				TimestampUnit:   tc.unit,
			}
			p := newJSONMetricsParser(t, cfg)
			input := []byte(fmt.Sprintf(`{"name":"x","value":1.0,"ts":%v}`, tc.value))
			m, err := p.ParseMetrics(input)
			require.NoError(t, err)
			dp := m.ResourceMetrics().At(0).ScopeMetrics().At(0).Metrics().At(0).Gauge().DataPoints().At(0)
			assert.NotZero(t, dp.Timestamp())
		})
	}
}

func TestJSONMetricsParser_MalformedLine_Skipped(t *testing.T) {
	p := newJSONMetricsParser(t, defaultJSONMetricsCfg())
	ts := time.Now().Unix()
	input := []byte(fmt.Sprintf(
		"not json at all\n"+`{"name":"cpu","value":0.5,"ts":%d}`,
		ts,
	))
	m, err := p.ParseMetrics(input)
	require.NoError(t, err)
	// Only the valid line should produce a metric.
	assert.Equal(t, 1, m.ResourceMetrics().At(0).ScopeMetrics().At(0).Metrics().Len())
}
