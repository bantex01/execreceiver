package parser

import (
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"
)

// MetricsParser parses raw command output into OTel metrics.
type MetricsParser interface {
	ParseMetrics(output []byte) (pmetric.Metrics, error)
}

// LogsParser parses raw command output into OTel logs.
type LogsParser interface {
	ParseLogs(output []byte) (plog.Logs, error)
}

// Config types for all parsers. These live in the parser package to avoid
// circular imports between the parser subpackage and the parent receiver package.

type GraphiteConfig struct {
	Templates   []string          `mapstructure:"templates"`
	DefaultTags map[string]string `mapstructure:"default_tags"`
	Separator   string            `mapstructure:"separator"`
}

type PrometheusConfig struct {
	InferTypes bool `mapstructure:"infer_types"`
}

type JSONMetricsConfig struct {
	MetricNameField string   `mapstructure:"metric_name_field"`
	ValueField      string   `mapstructure:"value_field"`
	TimestampField  string   `mapstructure:"timestamp_field"`
	TimestampUnit   string   `mapstructure:"timestamp_unit"`
	ExcludeFields   []string `mapstructure:"exclude_fields"`
}

type JSONLogsConfig struct {
	BodyField         string `mapstructure:"body_field"`
	SeverityTextField string `mapstructure:"severity_text_field"`
	TimestampField    string `mapstructure:"timestamp_field"`
	TimestampUnit     string `mapstructure:"timestamp_unit"`
}

type PlaintextConfig struct {
	Regex           string `mapstructure:"regex"`
	TimestampLayout string `mapstructure:"timestamp_layout"`
	DropNonMatching bool   `mapstructure:"drop_non_matching"`
}

type LogfmtConfig struct {
	BodyKey         string `mapstructure:"body_key"`
	SeverityKey     string `mapstructure:"severity_key"`
	TimestampKey    string `mapstructure:"timestamp_key"`
	TimestampLayout string `mapstructure:"timestamp_layout"`
}
