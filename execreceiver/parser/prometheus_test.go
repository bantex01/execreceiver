package parser

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.uber.org/zap"
)

func newPromParser(t *testing.T, inferTypes bool) *PrometheusParser {
	t.Helper()
	p, err := NewPrometheusParser(&PrometheusConfig{InferTypes: inferTypes}, zap.NewNop())
	require.NoError(t, err)
	return p
}

func TestPrometheusParser_NilConfig(t *testing.T) {
	p, err := NewPrometheusParser(nil, zap.NewNop())
	require.NoError(t, err)
	assert.True(t, p.cfg.InferTypes)
}

func TestPrometheusParser_EmptyInput(t *testing.T) {
	p := newPromParser(t, true)
	m, err := p.ParseMetrics([]byte{})
	require.NoError(t, err)
	assert.Equal(t, 0, m.ResourceMetrics().Len())
}

func TestPrometheusParser_Gauge(t *testing.T) {
	p := newPromParser(t, true)
	input := []byte(`
# HELP process_memory_bytes Current memory usage
# TYPE process_memory_bytes gauge
process_memory_bytes 104857600
`)
	m, err := p.ParseMetrics(input)
	require.NoError(t, err)

	sm := m.ResourceMetrics().At(0).ScopeMetrics().At(0)
	require.Equal(t, 1, sm.Metrics().Len())
	metric := sm.Metrics().At(0)
	assert.Equal(t, "process_memory_bytes", metric.Name())
	assert.Equal(t, "Current memory usage", metric.Description())
	assert.Equal(t, pmetric.MetricTypeGauge, metric.Type())
	assert.InDelta(t, 104857600.0, metric.Gauge().DataPoints().At(0).DoubleValue(), 1)
}

func TestPrometheusParser_Counter(t *testing.T) {
	p := newPromParser(t, true)
	input := []byte(`
# HELP http_requests_total Total HTTP requests
# TYPE http_requests_total counter
http_requests_total{method="get",code="200"} 1234
http_requests_total{method="post",code="201"} 56
`)
	m, err := p.ParseMetrics(input)
	require.NoError(t, err)

	sm := m.ResourceMetrics().At(0).ScopeMetrics().At(0)
	metric := sm.Metrics().At(0)
	assert.Equal(t, pmetric.MetricTypeSum, metric.Type())
	assert.True(t, metric.Sum().IsMonotonic())
	assert.Equal(t, pmetric.AggregationTemporalityCumulative, metric.Sum().AggregationTemporality())
	assert.Equal(t, 2, metric.Sum().DataPoints().Len())

	dp0 := metric.Sum().DataPoints().At(0)
	v, _ := dp0.Attributes().Get("method")
	assert.Equal(t, "get", v.Str())
	assert.InDelta(t, 1234.0, dp0.DoubleValue(), 0.1)
}

func TestPrometheusParser_Histogram(t *testing.T) {
	p := newPromParser(t, true)
	input := []byte(`
# HELP http_request_duration_seconds Request duration
# TYPE http_request_duration_seconds histogram
http_request_duration_seconds_bucket{le="0.1"} 100
http_request_duration_seconds_bucket{le="0.5"} 150
http_request_duration_seconds_bucket{le="+Inf"} 200
http_request_duration_seconds_sum 42.5
http_request_duration_seconds_count 200
`)
	m, err := p.ParseMetrics(input)
	require.NoError(t, err)

	sm := m.ResourceMetrics().At(0).ScopeMetrics().At(0)
	metric := sm.Metrics().At(0)
	assert.Equal(t, pmetric.MetricTypeHistogram, metric.Type())

	dp := metric.Histogram().DataPoints().At(0)
	assert.Equal(t, uint64(200), dp.Count())
	assert.InDelta(t, 42.5, dp.Sum(), 0.01)
	assert.Equal(t, 2, dp.ExplicitBounds().Len())
	assert.Equal(t, 3, dp.BucketCounts().Len())

	// per-range bucket counts: 100, 50, 50
	assert.Equal(t, uint64(100), dp.BucketCounts().At(0))
	assert.Equal(t, uint64(50), dp.BucketCounts().At(1))
	assert.Equal(t, uint64(50), dp.BucketCounts().At(2))
}

func TestPrometheusParser_Summary(t *testing.T) {
	p := newPromParser(t, true)
	input := []byte(`
# HELP rpc_duration_seconds RPC duration
# TYPE rpc_duration_seconds summary
rpc_duration_seconds{quantile="0.5"} 0.012
rpc_duration_seconds{quantile="0.9"} 0.025
rpc_duration_seconds_sum 100.0
rpc_duration_seconds_count 1000
`)
	m, err := p.ParseMetrics(input)
	require.NoError(t, err)

	sm := m.ResourceMetrics().At(0).ScopeMetrics().At(0)
	metric := sm.Metrics().At(0)
	assert.Equal(t, pmetric.MetricTypeSummary, metric.Type())

	dp := metric.Summary().DataPoints().At(0)
	assert.Equal(t, uint64(1000), dp.Count())
	assert.InDelta(t, 100.0, dp.Sum(), 0.01)
	assert.Equal(t, 2, dp.QuantileValues().Len())
	assert.InDelta(t, 0.5, dp.QuantileValues().At(0).Quantile(), 0.001)
	assert.InDelta(t, 0.012, dp.QuantileValues().At(0).Value(), 0.0001)
}

func TestPrometheusParser_InferTypesFalse_AllGauge(t *testing.T) {
	p := newPromParser(t, false)
	input := []byte(`
# TYPE http_requests_total counter
http_requests_total 999
`)
	m, err := p.ParseMetrics(input)
	require.NoError(t, err)

	sm := m.ResourceMetrics().At(0).ScopeMetrics().At(0)
	// When infer_types=false, counter becomes gauge.
	assert.Equal(t, pmetric.MetricTypeGauge, sm.Metrics().At(0).Type())
}

func TestPrometheusParser_MultipleMetrics(t *testing.T) {
	p := newPromParser(t, true)
	input := []byte(`
# TYPE metric_a gauge
metric_a 1.0
# TYPE metric_b gauge
metric_b 2.0
`)
	m, err := p.ParseMetrics(input)
	require.NoError(t, err)

	sm := m.ResourceMetrics().At(0).ScopeMetrics().At(0)
	assert.Equal(t, 2, sm.Metrics().Len())
}

func TestPrometheusParser_ScopeNameSet(t *testing.T) {
	p := newPromParser(t, true)
	input := []byte("# TYPE x gauge\nx 1\n")
	m, err := p.ParseMetrics(input)
	require.NoError(t, err)
	scope := m.ResourceMetrics().At(0).ScopeMetrics().At(0).Scope()
	assert.Equal(t, ScopeName, scope.Name())
}

func TestPrometheusParser_UntypedWithTotalSuffix(t *testing.T) {
	p := newPromParser(t, true)
	// UNTYPED with _total suffix should be inferred as counter.
	input := []byte("requests_total 42\n")
	m, err := p.ParseMetrics(input)
	require.NoError(t, err)
	sm := m.ResourceMetrics().At(0).ScopeMetrics().At(0)
	assert.Equal(t, pmetric.MetricTypeSum, sm.Metrics().At(0).Type())
}
