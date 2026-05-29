package execreceiver

import (
	"errors"
	"fmt"
	"time"

	"github.com/bantex01/execreceiver/execreceiver/parser"
)

// OutputType controls which OTel pipeline signal a script feeds.
type OutputType string

const (
	OutputMetrics OutputType = "metrics"
	OutputLogs    OutputType = "logs"
)

// ParserType identifies the parser used to interpret command stdout.
type ParserType string

const (
	ParserGraphite    ParserType = "graphite"
	ParserPrometheus  ParserType = "prometheus"
	ParserJSONMetrics ParserType = "json_metrics"
	ParserJSONLogs    ParserType = "json_logs"
	ParserPlaintext   ParserType = "plaintext"
	ParserLogfmt      ParserType = "logfmt"
)

var (
	validMetricParsers = map[ParserType]bool{
		ParserGraphite:    true,
		ParserPrometheus:  true,
		ParserJSONMetrics: true,
	}
	validLogParsers = map[ParserType]bool{
		ParserJSONLogs:  true,
		ParserPlaintext: true,
		ParserLogfmt:    true,
	}
)

// ScriptConfig defines a single command to execute on a schedule.
type ScriptConfig struct {
	Command            string                 `mapstructure:"command"`
	Args               []string               `mapstructure:"args"`
	Interval           time.Duration          `mapstructure:"interval"`
	Timeout            time.Duration          `mapstructure:"timeout"`
	Output             OutputType             `mapstructure:"output"`
	Parser             ParserType             `mapstructure:"parser"`
	ResourceAttributes map[string]string      `mapstructure:"resource_attributes"`
	Graphite           *parser.GraphiteConfig `mapstructure:"graphite"`
	Prometheus         *parser.PrometheusConfig  `mapstructure:"prometheus"`
	JSONMetrics        *parser.JSONMetricsConfig `mapstructure:"json_metrics"`
	JSONLogs           *parser.JSONLogsConfig    `mapstructure:"json_logs"`
	Plaintext          *parser.PlaintextConfig   `mapstructure:"plaintext"`
	Logfmt             *parser.LogfmtConfig      `mapstructure:"logfmt"`
}

// Config is the top-level receiver configuration.
type Config struct {
	Scripts []ScriptConfig `mapstructure:"scripts"`
}

// Validate checks all config constraints.
func (c *Config) Validate() error {
	if len(c.Scripts) == 0 {
		return errors.New("at least one script must be configured")
	}
	for i, s := range c.Scripts {
		if err := s.validate(); err != nil {
			return fmt.Errorf("scripts[%d]: %w", i, err)
		}
	}
	return nil
}

func (s *ScriptConfig) validate() error {
	if s.Command == "" {
		return errors.New("command must not be empty")
	}
	if s.Interval <= 0 {
		return errors.New("interval must be > 0")
	}
	if s.Timeout <= 0 {
		return errors.New("timeout must be > 0")
	}
	if s.Timeout >= s.Interval {
		return errors.New("timeout must be < interval")
	}

	switch s.Output {
	case OutputMetrics, OutputLogs:
	default:
		return fmt.Errorf("invalid output %q: must be 'metrics' or 'logs'", s.Output)
	}

	switch s.Parser {
	case ParserGraphite, ParserPrometheus, ParserJSONMetrics, ParserJSONLogs, ParserPlaintext, ParserLogfmt:
	default:
		return fmt.Errorf("invalid parser %q", s.Parser)
	}

	if s.Output == OutputMetrics && !validMetricParsers[s.Parser] {
		return fmt.Errorf("parser %q cannot be used with output=metrics", s.Parser)
	}
	if s.Output == OutputLogs && !validLogParsers[s.Parser] {
		return fmt.Errorf("parser %q cannot be used with output=logs", s.Parser)
	}

	if s.Parser == ParserGraphite && s.Graphite == nil {
		return errors.New("parser=graphite requires a graphite config block")
	}

	return nil
}
