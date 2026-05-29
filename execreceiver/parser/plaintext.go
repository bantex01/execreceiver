package parser

import (
	"bufio"
	"bytes"
	"fmt"
	"regexp"
	"strings"
	"time"

	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.uber.org/zap"
)

// PlaintextParser implements LogsParser where each stdout line becomes a log record.
type PlaintextParser struct {
	cfg    *PlaintextConfig
	logger *zap.Logger
	regex  *regexp.Regexp
	// named group indices from the compiled regex
	namedGroups map[string]int
}

// NewPlaintextParser constructs a PlaintextParser. cfg may be nil (no-op parser).
func NewPlaintextParser(cfg *PlaintextConfig, logger *zap.Logger) (*PlaintextParser, error) {
	if cfg == nil {
		cfg = &PlaintextConfig{}
	}

	p := &PlaintextParser{cfg: cfg, logger: logger}

	if cfg.Regex != "" {
		re, err := regexp.Compile(cfg.Regex)
		if err != nil {
			return nil, fmt.Errorf("invalid regex: %w", err)
		}
		p.regex = re
		p.namedGroups = make(map[string]int)
		for i, name := range re.SubexpNames() {
			if name != "" {
				p.namedGroups[name] = i
			}
		}
	}

	return p, nil
}

// ParseLogs parses each line of output as a log record.
func (p *PlaintextParser) ParseLogs(output []byte) (plog.Logs, error) {
	logs := plog.NewLogs()
	if len(bytes.TrimSpace(output)) == 0 {
		return logs, nil
	}

	rl := logs.ResourceLogs().AppendEmpty()
	sl := rl.ScopeLogs().AppendEmpty()
	sl.Scope().SetName(ScopeName)

	scanner := bufio.NewScanner(bytes.NewReader(output))
	for scanner.Scan() {
		line := scanner.Text()
		if strings.TrimSpace(line) == "" {
			continue
		}
		p.processLine(line, sl.LogRecords())
	}

	return logs, nil
}

func (p *PlaintextParser) processLine(line string, lrs plog.LogRecordSlice) {
	if p.regex == nil {
		lr := lrs.AppendEmpty()
		lr.Body().SetStr(line)
		lr.SetTimestamp(pcommon.NewTimestampFromTime(time.Now()))
		return
	}

	match := p.regex.FindStringSubmatch(line)
	if match == nil {
		if p.cfg.DropNonMatching {
			return
		}
		lr := lrs.AppendEmpty()
		lr.Body().SetStr(line)
		lr.SetTimestamp(pcommon.NewTimestampFromTime(time.Now()))
		return
	}

	lr := lrs.AppendEmpty()
	lr.SetTimestamp(pcommon.NewTimestampFromTime(time.Now()))

	for name, idx := range p.namedGroups {
		val := match[idx]
		switch name {
		case "body":
			lr.Body().SetStr(val)
		case "severity":
			lr.SetSeverityText(val)
			lr.SetSeverityNumber(parseSeverity(val))
		case "timestamp":
			if p.cfg.TimestampLayout != "" {
				if ts, err := time.Parse(p.cfg.TimestampLayout, val); err == nil {
					lr.SetTimestamp(pcommon.NewTimestampFromTime(ts))
				}
			}
		default:
			lr.Attributes().PutStr(name, val)
		}
	}

	// If no "body" group was captured, use the full line.
	if _, hasBody := p.namedGroups["body"]; !hasBody {
		lr.Body().SetStr(line)
	}
}
