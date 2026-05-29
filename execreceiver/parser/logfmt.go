package parser

import (
	"bytes"
	"time"

	gologfmt "github.com/go-logfmt/logfmt"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.uber.org/zap"
)

// LogfmtParser implements LogsParser for logfmt-encoded output.
type LogfmtParser struct {
	cfg    *LogfmtConfig
	logger *zap.Logger
}

// NewLogfmtParser constructs a LogfmtParser. cfg may be nil (defaults applied).
func NewLogfmtParser(cfg *LogfmtConfig, logger *zap.Logger) (*LogfmtParser, error) {
	if cfg == nil {
		cfg = &LogfmtConfig{}
	}
	c := *cfg
	// Apply defaults for well-known keys.
	if c.BodyKey == "" {
		c.BodyKey = "msg"
	}
	if c.SeverityKey == "" {
		c.SeverityKey = "level"
	}
	if c.TimestampKey == "" {
		c.TimestampKey = "ts"
	}
	return &LogfmtParser{cfg: &c, logger: logger}, nil
}

// ParseLogs parses each line of output as a logfmt record.
func (p *LogfmtParser) ParseLogs(output []byte) (plog.Logs, error) {
	logs := plog.NewLogs()
	if len(bytes.TrimSpace(output)) == 0 {
		return logs, nil
	}

	rl := logs.ResourceLogs().AppendEmpty()
	sl := rl.ScopeLogs().AppendEmpty()
	sl.Scope().SetName(ScopeName)

	decoder := gologfmt.NewDecoder(bytes.NewReader(output))
	for decoder.ScanRecord() {
		lr := sl.LogRecords().AppendEmpty()
		lr.SetTimestamp(pcommon.NewTimestampFromTime(time.Now()))

		for decoder.ScanKeyval() {
			key := string(decoder.Key())
			val := string(decoder.Value())

			switch key {
			case p.cfg.BodyKey:
				lr.Body().SetStr(val)
			case p.cfg.SeverityKey:
				lr.SetSeverityText(val)
				lr.SetSeverityNumber(parseSeverity(val))
			case p.cfg.TimestampKey:
				if p.cfg.TimestampLayout != "" {
					if ts, err := time.Parse(p.cfg.TimestampLayout, val); err == nil {
						lr.SetTimestamp(pcommon.NewTimestampFromTime(ts))
					} else {
						p.logger.Debug("could not parse timestamp",
							zap.String("value", val),
							zap.String("layout", p.cfg.TimestampLayout))
					}
				}
			default:
				lr.Attributes().PutStr(key, val)
			}
		}
	}

	if err := decoder.Err(); err != nil {
		p.logger.Warn("logfmt decode error", zap.Error(err))
	}

	return logs, nil
}
