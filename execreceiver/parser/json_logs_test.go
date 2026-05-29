package parser

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.uber.org/zap"
)

func newJSONLogsParser(t *testing.T, cfg *JSONLogsConfig) *JSONLogsParser {
	t.Helper()
	p, err := NewJSONLogsParser(cfg, zap.NewNop())
	require.NoError(t, err)
	return p
}

func TestJSONLogsParser_NilConfig(t *testing.T) {
	p, err := NewJSONLogsParser(nil, zap.NewNop())
	require.NoError(t, err)
	assert.NotNil(t, p)
}

func TestJSONLogsParser_EmptyInput(t *testing.T) {
	p := newJSONLogsParser(t, nil)
	l, err := p.ParseLogs([]byte{})
	require.NoError(t, err)
	assert.Equal(t, 0, l.ResourceLogs().Len())
}

func TestJSONLogsParser_NDJSON_BodyField(t *testing.T) {
	p := newJSONLogsParser(t, &JSONLogsConfig{
		BodyField:         "message",
		SeverityTextField: "level",
		TimestampField:    "ts",
		TimestampUnit:     "s",
	})
	ts := time.Now().Unix()
	input := []byte(fmt.Sprintf(
		`{"message":"hello world","level":"info","ts":%d,"host":"web01"}`,
		ts,
	))
	l, err := p.ParseLogs(input)
	require.NoError(t, err)

	lr := l.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0)
	assert.Equal(t, "hello world", lr.Body().Str())
	assert.Equal(t, "info", lr.SeverityText())
	assert.Equal(t, plog.SeverityNumberInfo, lr.SeverityNumber())
	v, ok := lr.Attributes().Get("host")
	assert.True(t, ok)
	assert.Equal(t, "web01", v.Str())
}

func TestJSONLogsParser_ArrayFormat(t *testing.T) {
	p := newJSONLogsParser(t, &JSONLogsConfig{BodyField: "msg"})
	input := []byte(`[{"msg":"first"},{"msg":"second"}]`)
	l, err := p.ParseLogs(input)
	require.NoError(t, err)
	assert.Equal(t, 2, l.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().Len())
}

func TestJSONLogsParser_NoBodyField_WholeObjectAsBody(t *testing.T) {
	p := newJSONLogsParser(t, &JSONLogsConfig{})
	input := []byte(`{"key":"val","num":42}`)
	l, err := p.ParseLogs(input)
	require.NoError(t, err)
	lr := l.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0)
	// Body should be the entire JSON object as a string.
	assert.NotEmpty(t, lr.Body().Str())
	assert.Contains(t, lr.Body().Str(), "key")
}

func TestJSONLogsParser_SeverityMapping(t *testing.T) {
	tests := []struct {
		input    string
		expected plog.SeverityNumber
	}{
		{"trace", plog.SeverityNumberTrace},
		{"debug", plog.SeverityNumberDebug},
		{"dbg", plog.SeverityNumberDebug},
		{"info", plog.SeverityNumberInfo},
		{"information", plog.SeverityNumberInfo},
		{"warn", plog.SeverityNumberWarn},
		{"warning", plog.SeverityNumberWarn},
		{"error", plog.SeverityNumberError},
		{"err", plog.SeverityNumberError},
		{"fatal", plog.SeverityNumberFatal},
		{"crit", plog.SeverityNumberFatal},
		{"critical", plog.SeverityNumberFatal},
		{"WARN", plog.SeverityNumberWarn},
		{"unknown_level", plog.SeverityNumberUnspecified},
	}

	p := newJSONLogsParser(t, &JSONLogsConfig{
		BodyField:         "msg",
		SeverityTextField: "level",
	})

	for _, tc := range tests {
		t.Run(tc.input, func(t *testing.T) {
			input := []byte(fmt.Sprintf(`{"msg":"test","level":"%s"}`, tc.input))
			l, err := p.ParseLogs(input)
			require.NoError(t, err)
			lr := l.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0)
			assert.Equal(t, tc.expected, lr.SeverityNumber())
		})
	}
}

func TestJSONLogsParser_TimestampField(t *testing.T) {
	p := newJSONLogsParser(t, &JSONLogsConfig{
		TimestampField: "ts",
		TimestampUnit:  "s",
	})
	input := []byte(`{"msg":"hello","ts":1716900000}`)
	l, err := p.ParseLogs(input)
	require.NoError(t, err)
	lr := l.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0)
	expected := int64(1716900000) * int64(1e9)
	assert.Equal(t, expected, int64(lr.Timestamp()))
}

func TestJSONLogsParser_MalformedLine_Skipped(t *testing.T) {
	p := newJSONLogsParser(t, &JSONLogsConfig{BodyField: "msg"})
	input := []byte("not json\n{\"msg\":\"valid\"}")
	l, err := p.ParseLogs(input)
	require.NoError(t, err)
	assert.Equal(t, 1, l.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().Len())
}

func TestJSONLogsParser_ScopeName(t *testing.T) {
	p := newJSONLogsParser(t, nil)
	l, err := p.ParseLogs([]byte(`{"x":"y"}`))
	require.NoError(t, err)
	scope := l.ResourceLogs().At(0).ScopeLogs().At(0).Scope()
	assert.Equal(t, ScopeName, scope.Name())
}

func TestJSONLogsParser_ReservedFieldsNotAttributes(t *testing.T) {
	p := newJSONLogsParser(t, &JSONLogsConfig{
		BodyField:         "msg",
		SeverityTextField: "level",
		TimestampField:    "ts",
	})
	input := []byte(`{"msg":"hello","level":"info","ts":1716900000,"host":"web01"}`)
	l, err := p.ParseLogs(input)
	require.NoError(t, err)
	lr := l.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0)

	_, hasMsg := lr.Attributes().Get("msg")
	assert.False(t, hasMsg, "body field should not be in attributes")
	_, hasLevel := lr.Attributes().Get("level")
	assert.False(t, hasLevel, "severity field should not be in attributes")
	_, hasTs := lr.Attributes().Get("ts")
	assert.False(t, hasTs, "timestamp field should not be in attributes")
	_, hasHost := lr.Attributes().Get("host")
	assert.True(t, hasHost, "non-reserved field should be in attributes")
}
