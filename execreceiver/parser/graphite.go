package parser

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.uber.org/zap"
)

const (
	defaultSeparator = "_"
	segMeasurement   = "measurement"
	segField         = "field"
	segFieldGreedy   = "field*"
	segSkip          = "_"
)

// GraphiteParser implements MetricsParser for the Graphite line protocol.
type GraphiteParser struct {
	cfg    *GraphiteConfig
	logger *zap.Logger
}

// NewGraphiteParser constructs a GraphiteParser, applying defaults.
func NewGraphiteParser(cfg *GraphiteConfig, logger *zap.Logger) (*GraphiteParser, error) {
	if cfg == nil {
		return nil, errors.New("graphite config is required")
	}
	sep := cfg.Separator
	if sep == "" {
		sep = defaultSeparator
	}
	c := *cfg
	c.Separator = sep
	return &GraphiteParser{cfg: &c, logger: logger}, nil
}

// ParseMetrics parses Graphite line-protocol output into OTel metrics.
// Lines that fail to parse are skipped with a warning; partial results are returned.
func (p *GraphiteParser) ParseMetrics(output []byte) (pmetric.Metrics, error) {
	metrics := pmetric.NewMetrics()
	rm := metrics.ResourceMetrics().AppendEmpty()

	for k, v := range p.cfg.DefaultTags {
		rm.Resource().Attributes().PutStr(k, v)
	}

	sm := rm.ScopeMetrics().AppendEmpty()
	sm.Scope().SetName(ScopeName)

	// metricIdx tracks metric name → index in sm.Metrics() for grouping data points.
	metricIdx := map[string]int{}

	scanner := bufio.NewScanner(bytes.NewReader(output))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		metricName, dp, err := p.parseLine(line)
		if err != nil {
			p.logger.Warn("skipping unparseable graphite line", zap.String("line", line), zap.Error(err))
			continue
		}

		idx, exists := metricIdx[metricName]
		if !exists {
			m := sm.Metrics().AppendEmpty()
			m.SetName(metricName)
			m.SetEmptyGauge()
			idx = sm.Metrics().Len() - 1
			metricIdx[metricName] = idx
		}

		newDP := sm.Metrics().At(idx).Gauge().DataPoints().AppendEmpty()
		dp.CopyTo(newDP)
	}

	return metrics, nil
}

func (p *GraphiteParser) parseLine(line string) (string, pmetric.NumberDataPoint, error) {
	var dp pmetric.NumberDataPoint

	parts := strings.Fields(line)
	if len(parts) != 3 {
		return "", dp, fmt.Errorf("expected 3 fields, got %d", len(parts))
	}

	path := parts[0]
	rawVal := parts[1]
	rawTS := parts[2]

	val, err := strconv.ParseFloat(rawVal, 64)
	if err != nil {
		return "", dp, fmt.Errorf("invalid value %q: %w", rawVal, err)
	}

	tsUnix, err := strconv.ParseInt(rawTS, 10, 64)
	if err != nil {
		return "", dp, fmt.Errorf("invalid timestamp %q: %w", rawTS, err)
	}

	pathSegs := strings.Split(path, ".")
	tmpl := p.findTemplate(pathSegs)

	metricName, attrs := p.applyTemplate(pathSegs, tmpl)
	if metricName == "" {
		metricName = path
	}

	dp = pmetric.NewNumberDataPoint()
	dp.SetDoubleValue(val)
	dp.SetTimestamp(pcommon.NewTimestampFromTime(time.Unix(tsUnix, 0)))
	for k, v := range attrs {
		dp.Attributes().PutStr(k, v)
	}

	return metricName, dp, nil
}

// findTemplate picks the best matching template for a path split into segments.
// Preference: templates whose expected length equals pathLen; then templates with field*.
func (p *GraphiteParser) findTemplate(pathSegs []string) string {
	pathLen := len(pathSegs)

	for _, tmpl := range p.cfg.Templates {
		tSegs := strings.Split(tmpl, ".")
		tLen := len(tSegs)
		hasGreedy := tLen > 0 && tSegs[tLen-1] == segFieldGreedy

		if hasGreedy && pathLen >= tLen {
			return tmpl
		}
		if !hasGreedy && pathLen == tLen {
			return tmpl
		}
	}

	if len(p.cfg.Templates) > 0 {
		return p.cfg.Templates[0]
	}
	return ""
}

// applyTemplate maps path segments to metric name and tag attributes using the template.
func (p *GraphiteParser) applyTemplate(pathSegs []string, tmpl string) (metricName string, attrs map[string]string) {
	attrs = map[string]string{}
	if tmpl == "" {
		return strings.Join(pathSegs, p.cfg.Separator), attrs
	}

	tSegs := strings.Split(tmpl, ".")
	var measurements []string

	for i, ts := range tSegs {
		if i >= len(pathSegs) {
			break
		}
		ps := pathSegs[i]

		switch {
		case ts == segSkip:
			// intentionally skipped
		case ts == segMeasurement:
			measurements = append(measurements, ps)
		case ts == segField:
			attrs["field"] = ps
		case ts == segFieldGreedy:
			attrs["field"] = strings.Join(pathSegs[i:], p.cfg.Separator)
			goto done
		default:
			// ts is a tag name; value comes from the path segment
			attrs[ts] = ps
		}
	}

done:
	metricName = strings.Join(measurements, p.cfg.Separator)
	return
}

// CommandBasename extracts the basename of a command path for use as service.name.
func CommandBasename(command string) string {
	return filepath.Base(command)
}
