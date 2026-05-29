package parser

import (
	"bufio"
	"bytes"
	"encoding/json"
	"strings"
	"time"

	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.uber.org/zap"
)

// JSONLogsParser implements LogsParser for JSON log objects.
type JSONLogsParser struct {
	cfg        *JSONLogsConfig
	logger     *zap.Logger
	reservedKeys map[string]bool
}

// NewJSONLogsParser constructs a JSONLogsParser. cfg may be nil (defaults applied).
func NewJSONLogsParser(cfg *JSONLogsConfig, logger *zap.Logger) (*JSONLogsParser, error) {
	if cfg == nil {
		cfg = &JSONLogsConfig{}
	}
	unit := cfg.TimestampUnit
	if unit == "" {
		unit = "s"
	}
	c := *cfg
	c.TimestampUnit = unit

	reserved := map[string]bool{}
	if c.BodyField != "" {
		reserved[c.BodyField] = true
	}
	if c.SeverityTextField != "" {
		reserved[c.SeverityTextField] = true
	}
	if c.TimestampField != "" {
		reserved[c.TimestampField] = true
	}

	return &JSONLogsParser{cfg: &c, logger: logger, reservedKeys: reserved}, nil
}

// ParseLogs parses NDJSON or a JSON array of log objects.
func (p *JSONLogsParser) ParseLogs(output []byte) (plog.Logs, error) {
	logs := plog.NewLogs()
	trimmed := bytes.TrimSpace(output)
	if len(trimmed) == 0 {
		return logs, nil
	}

	rl := logs.ResourceLogs().AppendEmpty()
	sl := rl.ScopeLogs().AppendEmpty()
	sl.Scope().SetName(ScopeName)

	var objs []map[string]interface{}
	if trimmed[0] == '[' {
		if err := json.Unmarshal(trimmed, &objs); err != nil {
			return logs, err
		}
	} else {
		scanner := bufio.NewScanner(bytes.NewReader(trimmed))
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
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
		p.processObject(obj, sl.LogRecords())
	}

	return logs, nil
}

func (p *JSONLogsParser) processObject(obj map[string]interface{}, lrs plog.LogRecordSlice) {
	lr := lrs.AppendEmpty()

	// Body
	if p.cfg.BodyField != "" {
		if v, ok := obj[p.cfg.BodyField]; ok {
			if s, ok := v.(string); ok {
				lr.Body().SetStr(s)
			}
		}
	} else {
		// Entire object as JSON string body.
		if b, err := json.Marshal(obj); err == nil {
			lr.Body().SetStr(string(b))
		}
	}

	// Severity
	if p.cfg.SeverityTextField != "" {
		if v, ok := obj[p.cfg.SeverityTextField]; ok {
			if s, ok := v.(string); ok {
				lr.SetSeverityText(s)
				lr.SetSeverityNumber(parseSeverity(s))
			}
		}
	}

	// Timestamp
	if p.cfg.TimestampField != "" {
		if v, ok := obj[p.cfg.TimestampField]; ok {
			if tsVal, ok := v.(float64); ok {
				lr.SetTimestamp(timestampFromNumeric(tsVal, p.cfg.TimestampUnit))
			}
		}
	}
	if lr.Timestamp() == 0 {
		lr.SetTimestamp(pcommon.NewTimestampFromTime(time.Now()))
	}

	// Remaining fields → attributes
	for k, v := range obj {
		if !p.reservedKeys[k] {
			setAttributeFromInterface(lr.Attributes(), k, v)
		}
	}
}
