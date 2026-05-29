package parser

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.uber.org/zap"
)

// JSONMetricsParser implements MetricsParser for JSON metric objects.
type JSONMetricsParser struct {
	cfg    *JSONMetricsConfig
	logger *zap.Logger
	// precomputed exclude set
	excludeSet map[string]bool
}

// NewJSONMetricsParser constructs a JSONMetricsParser. cfg must not be nil.
func NewJSONMetricsParser(cfg *JSONMetricsConfig, logger *zap.Logger) (*JSONMetricsParser, error) {
	if cfg == nil {
		return nil, errors.New("json_metrics config is required")
	}
	if cfg.MetricNameField == "" {
		return nil, errors.New("json_metrics: metric_name_field must not be empty")
	}
	if cfg.ValueField == "" {
		return nil, errors.New("json_metrics: value_field must not be empty")
	}
	unit := cfg.TimestampUnit
	if unit == "" {
		unit = "s"
	}
	c := *cfg
	c.TimestampUnit = unit

	exclude := make(map[string]bool, len(cfg.ExcludeFields)+3)
	exclude[cfg.MetricNameField] = true
	exclude[cfg.ValueField] = true
	if cfg.TimestampField != "" {
		exclude[cfg.TimestampField] = true
	}
	for _, f := range cfg.ExcludeFields {
		exclude[f] = true
	}

	return &JSONMetricsParser{cfg: &c, logger: logger, excludeSet: exclude}, nil
}

// ParseMetrics parses NDJSON or a JSON array of metric objects.
func (p *JSONMetricsParser) ParseMetrics(output []byte) (pmetric.Metrics, error) {
	metrics := pmetric.NewMetrics()
	trimmed := bytes.TrimSpace(output)
	if len(trimmed) == 0 {
		return metrics, nil
	}

	rm := metrics.ResourceMetrics().AppendEmpty()
	sm := rm.ScopeMetrics().AppendEmpty()
	sm.Scope().SetName(ScopeName)
	metricIdx := map[string]int{}

	var objs []map[string]interface{}
	if trimmed[0] == '[' {
		if err := json.Unmarshal(trimmed, &objs); err != nil {
			return metrics, err
		}
	} else {
		scanner := bufio.NewScanner(bytes.NewReader(trimmed))
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			var obj map[string]interface{}
			if err := json.Unmarshal([]byte(line), &obj); err != nil {
				p.logger.Warn("skipping unparseable json line", zap.String("line", line), zap.Error(err))
				continue
			}
			objs = append(objs, obj)
		}
	}

	for _, obj := range objs {
		p.processObject(obj, sm, metricIdx)
	}

	return metrics, nil
}

func (p *JSONMetricsParser) processObject(obj map[string]interface{}, sm pmetric.ScopeMetrics, metricIdx map[string]int) {
	nameRaw, ok := obj[p.cfg.MetricNameField]
	if !ok {
		p.logger.Warn("object missing metric_name_field", zap.String("field", p.cfg.MetricNameField))
		return
	}
	name, ok := nameRaw.(string)
	if !ok || name == "" {
		p.logger.Warn("metric_name_field is not a string", zap.Any("value", nameRaw))
		return
	}

	valRaw, ok := obj[p.cfg.ValueField]
	if !ok {
		p.logger.Warn("object missing value_field", zap.String("field", p.cfg.ValueField))
		return
	}
	val, ok := valRaw.(float64)
	if !ok {
		p.logger.Warn("value_field is not numeric", zap.Any("value", valRaw))
		return
	}

	// Find or create the metric entry.
	idx, exists := metricIdx[name]
	if !exists {
		m := sm.Metrics().AppendEmpty()
		m.SetName(name)
		m.SetEmptyGauge()
		idx = sm.Metrics().Len() - 1
		metricIdx[name] = idx
	}

	dp := sm.Metrics().At(idx).Gauge().DataPoints().AppendEmpty()
	dp.SetDoubleValue(val)

	if p.cfg.TimestampField != "" {
		if tsRaw, ok := obj[p.cfg.TimestampField]; ok {
			if tsVal, ok := tsRaw.(float64); ok {
				dp.SetTimestamp(timestampFromNumeric(tsVal, p.cfg.TimestampUnit))
			}
		}
	}
	if dp.Timestamp() == 0 {
		dp.SetTimestamp(pcommon.NewTimestampFromTime(time.Now()))
	}

	// All non-excluded fields become data point attributes.
	for k, v := range obj {
		if !p.excludeSet[k] {
			setAttributeFromInterface(dp.Attributes(), k, v)
		}
	}
}
