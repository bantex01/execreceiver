package execreceiver

import (
	"testing"
	"time"

	"github.com/bantex01/execreceiver/execreceiver/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func validGraphiteScript() ScriptConfig {
	return ScriptConfig{
		Command:  "/usr/bin/check",
		Interval: 60 * time.Second,
		Timeout:  10 * time.Second,
		Output:   OutputMetrics,
		Parser:   ParserGraphite,
		Graphite: &parser.GraphiteConfig{
			Templates: []string{"measurement.measurement.field*"},
		},
	}
}

func TestConfigValidate(t *testing.T) {
	tests := []struct {
		name    string
		cfg     Config
		wantErr string
	}{
		{
			name:    "no scripts",
			cfg:     Config{},
			wantErr: "at least one script",
		},
		{
			name:    "valid graphite script",
			cfg:     Config{Scripts: []ScriptConfig{validGraphiteScript()}},
			wantErr: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.cfg.Validate()
			if tc.wantErr == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tc.wantErr)
			}
		})
	}
}

func TestScriptConfigValidate(t *testing.T) {
	base := validGraphiteScript()

	tests := []struct {
		name    string
		mutate  func(*ScriptConfig)
		wantErr string
	}{
		{
			name:    "valid",
			mutate:  func(_ *ScriptConfig) {},
			wantErr: "",
		},
		{
			name:    "empty command",
			mutate:  func(s *ScriptConfig) { s.Command = "" },
			wantErr: "command must not be empty",
		},
		{
			name:    "zero interval",
			mutate:  func(s *ScriptConfig) { s.Interval = 0 },
			wantErr: "interval must be > 0",
		},
		{
			name:    "zero timeout",
			mutate:  func(s *ScriptConfig) { s.Timeout = 0 },
			wantErr: "timeout must be > 0",
		},
		{
			name:    "timeout >= interval",
			mutate:  func(s *ScriptConfig) { s.Timeout = s.Interval },
			wantErr: "timeout must be < interval",
		},
		{
			name:    "invalid output",
			mutate:  func(s *ScriptConfig) { s.Output = "traces" },
			wantErr: "invalid output",
		},
		{
			name:    "invalid parser",
			mutate:  func(s *ScriptConfig) { s.Parser = "xml" },
			wantErr: "invalid parser",
		},
		{
			name: "metrics output with log parser",
			mutate: func(s *ScriptConfig) {
				s.Parser = ParserLogfmt
				s.Graphite = nil
			},
			wantErr: "cannot be used with output=metrics",
		},
		{
			name: "logs output with metrics parser",
			mutate: func(s *ScriptConfig) {
				s.Output = OutputLogs
				s.Parser = ParserGraphite
			},
			wantErr: "cannot be used with output=logs",
		},
		{
			name: "graphite parser without graphite block",
			mutate: func(s *ScriptConfig) {
				s.Graphite = nil
			},
			wantErr: "requires a graphite config block",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := base
			tc.mutate(&s)
			err := s.validate()
			if tc.wantErr == "" {
				assert.NoError(t, err)
			} else {
				assert.ErrorContains(t, err, tc.wantErr)
			}
		})
	}
}
