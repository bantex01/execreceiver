package parser

import (
	"strings"
	"time"

	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
)

const ScopeName = "github.com/bantex01/execreceiver"

// parseSeverity converts a severity string to an OTel SeverityNumber.
func parseSeverity(s string) plog.SeverityNumber {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "trace", "trace2", "trace3", "trace4":
		return plog.SeverityNumberTrace
	case "debug", "dbg":
		return plog.SeverityNumberDebug
	case "info", "information":
		return plog.SeverityNumberInfo
	case "warn", "warning":
		return plog.SeverityNumberWarn
	case "error", "err":
		return plog.SeverityNumberError
	case "fatal", "crit", "critical":
		return plog.SeverityNumberFatal
	default:
		return plog.SeverityNumberUnspecified
	}
}

// timestampFromNumeric converts a numeric value + unit string to an OTel timestamp.
func timestampFromNumeric(v float64, unit string) pcommon.Timestamp {
	switch unit {
	case "ms":
		return pcommon.NewTimestampFromTime(time.UnixMilli(int64(v)))
	case "us":
		return pcommon.NewTimestampFromTime(time.UnixMicro(int64(v)))
	case "ns":
		return pcommon.NewTimestampFromTime(time.Unix(0, int64(v)))
	default: // "s"
		return pcommon.NewTimestampFromTime(time.Unix(int64(v), 0))
	}
}

// setAttributeFromInterface writes a map[string]interface{} value as a pcommon.Map attribute.
// Strings, floats, ints, and bools are handled; other types are skipped.
func setAttributeFromInterface(m pcommon.Map, key string, v interface{}) {
	switch val := v.(type) {
	case string:
		m.PutStr(key, val)
	case float64:
		m.PutDouble(key, val)
	case bool:
		m.PutBool(key, val)
	case nil:
		// skip null values
	}
}
