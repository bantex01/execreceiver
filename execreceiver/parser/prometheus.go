package parser

import (
	"bytes"
	"errors"
	"io"
	"math"
	"sort"
	"strings"
	"time"

	dto "github.com/prometheus/client_model/go"
	"github.com/prometheus/common/expfmt"
	"github.com/prometheus/common/model"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.uber.org/zap"
)


// PrometheusParser implements MetricsParser for Prometheus text exposition format.
type PrometheusParser struct {
	cfg    *PrometheusConfig
	logger *zap.Logger
}

// NewPrometheusParser constructs a PrometheusParser. cfg may be nil (defaults applied).
func NewPrometheusParser(cfg *PrometheusConfig, logger *zap.Logger) (*PrometheusParser, error) {
	if cfg == nil {
		cfg = &PrometheusConfig{InferTypes: true}
	}
	return &PrometheusParser{cfg: cfg, logger: logger}, nil
}

// ParseMetrics parses Prometheus text exposition format into OTel metrics.
func (p *PrometheusParser) ParseMetrics(output []byte) (pmetric.Metrics, error) {
	metrics := pmetric.NewMetrics()
	if len(bytes.TrimSpace(output)) == 0 {
		return metrics, nil
	}

	// NewTextParser requires an explicit validation scheme; zero-value panics.
	tp := expfmt.NewTextParser(model.LegacyValidation)
	mfs, err := tp.TextToMetricFamilies(bytes.NewReader(output))
	if err != nil && !errors.Is(err, io.EOF) {
		// TextToMetricFamilies returns a partial result on error — log and continue.
		p.logger.Warn("prometheus parse encountered errors", zap.Error(err))
	}
	if len(mfs) == 0 {
		return metrics, nil
	}

	rm := metrics.ResourceMetrics().AppendEmpty()
	sm := rm.ScopeMetrics().AppendEmpty()
	sm.Scope().SetName(ScopeName)

	names := make([]string, 0, len(mfs))
	for name := range mfs {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		if err := p.convertFamily(sm, mfs[name]); err != nil {
			p.logger.Warn("skipping metric family", zap.String("name", name), zap.Error(err))
		}
	}

	return metrics, nil
}

func (p *PrometheusParser) convertFamily(sm pmetric.ScopeMetrics, mf *dto.MetricFamily) error {
	m := sm.Metrics().AppendEmpty()
	m.SetName(mf.GetName())
	m.SetDescription(mf.GetHelp())

	metricType := mf.GetType()

	if !p.cfg.InferTypes {
		metricType = dto.MetricType_GAUGE
	} else if metricType == dto.MetricType_UNTYPED {
		if strings.HasSuffix(mf.GetName(), "_total") {
			metricType = dto.MetricType_COUNTER
		} else {
			metricType = dto.MetricType_GAUGE
		}
	}

	switch metricType {
	case dto.MetricType_COUNTER:
		return p.convertCounter(m, mf)
	case dto.MetricType_HISTOGRAM:
		return p.convertHistogram(m, mf)
	case dto.MetricType_SUMMARY:
		return p.convertSummary(m, mf)
	default: // GAUGE, UNTYPED after fallback
		return p.convertGauge(m, mf)
	}
}

func (p *PrometheusParser) convertGauge(m pmetric.Metric, mf *dto.MetricFamily) error {
	m.SetEmptyGauge()
	for _, metric := range mf.Metric {
		dp := m.Gauge().DataPoints().AppendEmpty()
		promLabelsToAttrs(metric.Label, dp.Attributes())
		dp.SetTimestamp(promTimestamp(metric.TimestampMs))
		dp.SetDoubleValue(metric.GetGauge().GetValue())
	}
	return nil
}

func (p *PrometheusParser) convertCounter(m pmetric.Metric, mf *dto.MetricFamily) error {
	m.SetEmptySum()
	m.Sum().SetIsMonotonic(true)
	m.Sum().SetAggregationTemporality(pmetric.AggregationTemporalityCumulative)
	for _, metric := range mf.Metric {
		dp := m.Sum().DataPoints().AppendEmpty()
		promLabelsToAttrs(metric.Label, dp.Attributes())
		dp.SetTimestamp(promTimestamp(metric.TimestampMs))
		dp.SetDoubleValue(metric.GetCounter().GetValue())
	}
	return nil
}

func (p *PrometheusParser) convertHistogram(m pmetric.Metric, mf *dto.MetricFamily) error {
	m.SetEmptyHistogram()
	m.Histogram().SetAggregationTemporality(pmetric.AggregationTemporalityCumulative)
	for _, metric := range mf.Metric {
		dp := m.Histogram().DataPoints().AppendEmpty()
		promLabelsToAttrs(metric.Label, dp.Attributes())
		dp.SetTimestamp(promTimestamp(metric.TimestampMs))

		h := metric.GetHistogram()
		dp.SetCount(h.GetSampleCount())
		dp.SetSum(h.GetSampleSum())

		buckets := h.GetBucket()
		sort.Slice(buckets, func(i, j int) bool {
			return buckets[i].GetUpperBound() < buckets[j].GetUpperBound()
		})

		// Convert Prometheus cumulative counts to per-range counts for OTel.
		var prevCount uint64
		for _, b := range buckets {
			if math.IsInf(b.GetUpperBound(), 1) {
				continue
			}
			dp.ExplicitBounds().Append(b.GetUpperBound())
			cum := b.GetCumulativeCount()
			dp.BucketCounts().Append(cum - prevCount)
			prevCount = cum
		}
		dp.BucketCounts().Append(h.GetSampleCount() - prevCount)
	}
	return nil
}

func (p *PrometheusParser) convertSummary(m pmetric.Metric, mf *dto.MetricFamily) error {
	m.SetEmptySummary()
	for _, metric := range mf.Metric {
		dp := m.Summary().DataPoints().AppendEmpty()
		promLabelsToAttrs(metric.Label, dp.Attributes())
		dp.SetTimestamp(promTimestamp(metric.TimestampMs))

		s := metric.GetSummary()
		dp.SetCount(s.GetSampleCount())
		dp.SetSum(s.GetSampleSum())
		for _, q := range s.Quantile {
			qv := dp.QuantileValues().AppendEmpty()
			qv.SetQuantile(q.GetQuantile())
			qv.SetValue(q.GetValue())
		}
	}
	return nil
}

func promLabelsToAttrs(labels []*dto.LabelPair, attrs pcommon.Map) {
	for _, lp := range labels {
		attrs.PutStr(lp.GetName(), lp.GetValue())
	}
}

func promTimestamp(tsMs *int64) pcommon.Timestamp {
	if tsMs != nil {
		return pcommon.NewTimestampFromTime(time.UnixMilli(*tsMs))
	}
	return pcommon.NewTimestampFromTime(time.Now())
}
