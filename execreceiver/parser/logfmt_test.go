package parser

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.uber.org/zap"
)

func newLogfmtParser(t *testing.T, cfg *LogfmtConfig) *LogfmtParser {
	t.Helper()
	p, err := NewLogfmtParser(cfg, zap.NewNop())
	require.NoError(t, err)
	return p
}

func TestLogfmtParser_NilConfig_Defaults(t *testing.T) {
	p, err := NewLogfmtParser(nil, zap.NewNop())
	require.NoError(t, err)
	assert.Equal(t, "msg", p.cfg.BodyKey)
	assert.Equal(t, "level", p.cfg.SeverityKey)
	assert.Equal(t, "ts", p.cfg.TimestampKey)
}

func TestLogfmtParser_EmptyInput(t *testing.T) {
	p := newLogfmtParser(t, nil)
	l, err := p.ParseLogs([]byte{})
	require.NoError(t, err)
	assert.Equal(t, 0, l.ResourceLogs().Len())
}

func TestLogfmtParser_BasicParsing(t *testing.T) {
	p := newLogfmtParser(t, nil)
	input := []byte(`level=info msg="user logged in" user=alex host=web01`)
	l, err := p.ParseLogs(input)
	require.NoError(t, err)

	lr := l.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0)
	assert.Equal(t, "user logged in", lr.Body().Str())
	assert.Equal(t, "info", lr.SeverityText())
	assert.Equal(t, plog.SeverityNumberInfo, lr.SeverityNumber())

	v, ok := lr.Attributes().Get("user")
	assert.True(t, ok)
	assert.Equal(t, "alex", v.Str())
	v, ok = lr.Attributes().Get("host")
	assert.True(t, ok)
	assert.Equal(t, "web01", v.Str())
}

func TestLogfmtParser_MultipleRecords(t *testing.T) {
	p := newLogfmtParser(t, nil)
	input := []byte("msg=first\nmsg=second\nmsg=third\n")
	l, err := p.ParseLogs(input)
	require.NoError(t, err)

	lrs := l.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords()
	assert.Equal(t, 3, lrs.Len())
	assert.Equal(t, "first", lrs.At(0).Body().Str())
	assert.Equal(t, "second", lrs.At(1).Body().Str())
	assert.Equal(t, "third", lrs.At(2).Body().Str())
}

func TestLogfmtParser_CustomKeys(t *testing.T) {
	p := newLogfmtParser(t, &LogfmtConfig{
		BodyKey:     "message",
		SeverityKey: "severity",
		TimestampKey: "time",
	})
	input := []byte(`severity=warn message="disk full" time=2024-05-28T12:00:00Z host=srv01`)
	l, err := p.ParseLogs(input)
	require.NoError(t, err)

	lr := l.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0)
	assert.Equal(t, "disk full", lr.Body().Str())
	assert.Equal(t, plog.SeverityNumberWarn, lr.SeverityNumber())
}

func TestLogfmtParser_SeverityMapping(t *testing.T) {
	tests := []struct {
		level    string
		expected plog.SeverityNumber
	}{
		{"debug", plog.SeverityNumberDebug},
		{"info", plog.SeverityNumberInfo},
		{"warn", plog.SeverityNumberWarn},
		{"error", plog.SeverityNumberError},
		{"fatal", plog.SeverityNumberFatal},
	}

	p := newLogfmtParser(t, nil)
	for _, tc := range tests {
		t.Run(tc.level, func(t *testing.T) {
			input := []byte("level=" + tc.level + " msg=test")
			l, err := p.ParseLogs(input)
			require.NoError(t, err)
			lr := l.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0)
			assert.Equal(t, tc.expected, lr.SeverityNumber())
		})
	}
}

func TestLogfmtParser_TimestampParsing(t *testing.T) {
	p := newLogfmtParser(t, &LogfmtConfig{
		TimestampLayout: "2006-01-02T15:04:05Z07:00",
	})
	input := []byte(`ts=2024-05-28T12:00:00Z msg=hello`)
	l, err := p.ParseLogs(input)
	require.NoError(t, err)

	lr := l.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0)
	assert.NotZero(t, lr.Timestamp())
}

func TestLogfmtParser_SpecialKeysNotInAttributes(t *testing.T) {
	p := newLogfmtParser(t, nil)
	input := []byte(`level=info msg="hello" ts=2024-01-01 host=web01`)
	l, err := p.ParseLogs(input)
	require.NoError(t, err)

	lr := l.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0)
	_, hasMsg := lr.Attributes().Get("msg")
	assert.False(t, hasMsg)
	_, hasLevel := lr.Attributes().Get("level")
	assert.False(t, hasLevel)
	_, hasTs := lr.Attributes().Get("ts")
	assert.False(t, hasTs)
	_, hasHost := lr.Attributes().Get("host")
	assert.True(t, hasHost)
}

func TestLogfmtParser_ScopeName(t *testing.T) {
	p := newLogfmtParser(t, nil)
	l, err := p.ParseLogs([]byte("msg=hello"))
	require.NoError(t, err)
	assert.Equal(t, ScopeName, l.ResourceLogs().At(0).ScopeLogs().At(0).Scope().Name())
}

func TestLogfmtParser_ValueWithSpaces(t *testing.T) {
	p := newLogfmtParser(t, nil)
	input := []byte(`msg="hello world" level=info`)
	l, err := p.ParseLogs(input)
	require.NoError(t, err)
	lr := l.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0)
	assert.Equal(t, "hello world", lr.Body().Str())
}
