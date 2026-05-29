package parser

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.uber.org/zap"
)

func newPlaintextParser(t *testing.T, cfg *PlaintextConfig) *PlaintextParser {
	t.Helper()
	p, err := NewPlaintextParser(cfg, zap.NewNop())
	require.NoError(t, err)
	return p
}

func TestPlaintextParser_NilConfig(t *testing.T) {
	p, err := NewPlaintextParser(nil, zap.NewNop())
	require.NoError(t, err)
	assert.NotNil(t, p)
}

func TestPlaintextParser_InvalidRegex(t *testing.T) {
	_, err := NewPlaintextParser(&PlaintextConfig{Regex: "["}, zap.NewNop())
	assert.ErrorContains(t, err, "invalid regex")
}

func TestPlaintextParser_EmptyInput(t *testing.T) {
	p := newPlaintextParser(t, nil)
	l, err := p.ParseLogs([]byte{})
	require.NoError(t, err)
	assert.Equal(t, 0, l.ResourceLogs().Len())
}

func TestPlaintextParser_NoRegex_EachLineIsBody(t *testing.T) {
	p := newPlaintextParser(t, &PlaintextConfig{})
	input := []byte("line one\nline two\nline three\n")
	l, err := p.ParseLogs(input)
	require.NoError(t, err)

	lrs := l.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords()
	assert.Equal(t, 3, lrs.Len())
	assert.Equal(t, "line one", lrs.At(0).Body().Str())
	assert.Equal(t, "line two", lrs.At(1).Body().Str())
	assert.Equal(t, "line three", lrs.At(2).Body().Str())
}

func TestPlaintextParser_EmptyLinesSkipped(t *testing.T) {
	p := newPlaintextParser(t, nil)
	input := []byte("line one\n\n  \nline two\n")
	l, err := p.ParseLogs(input)
	require.NoError(t, err)
	assert.Equal(t, 2, l.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().Len())
}

func TestPlaintextParser_WithRegex_NamedGroups(t *testing.T) {
	p := newPlaintextParser(t, &PlaintextConfig{
		Regex: `^(?P<user>\S+)\s+(?P<tty>\S+)\s+(?P<body>.+)$`,
	})
	input := []byte("alex pts/0 some session info")
	l, err := p.ParseLogs(input)
	require.NoError(t, err)

	lr := l.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0)
	assert.Equal(t, "some session info", lr.Body().Str())
	v, ok := lr.Attributes().Get("user")
	assert.True(t, ok)
	assert.Equal(t, "alex", v.Str())
	v, ok = lr.Attributes().Get("tty")
	assert.True(t, ok)
	assert.Equal(t, "pts/0", v.Str())
}

func TestPlaintextParser_WithRegex_SeverityGroup(t *testing.T) {
	p := newPlaintextParser(t, &PlaintextConfig{
		Regex: `^(?P<severity>\w+)\s+(?P<body>.+)$`,
	})
	input := []byte("error something went wrong")
	l, err := p.ParseLogs(input)
	require.NoError(t, err)

	lr := l.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0)
	assert.Equal(t, "error", lr.SeverityText())
	assert.Equal(t, plog.SeverityNumberError, lr.SeverityNumber())
	assert.Equal(t, "something went wrong", lr.Body().Str())
}

func TestPlaintextParser_WithRegex_TimestampGroup(t *testing.T) {
	p := newPlaintextParser(t, &PlaintextConfig{
		Regex:           `^(?P<timestamp>\S+)\s+(?P<body>.+)$`,
		TimestampLayout: "2006-01-02T15:04:05Z07:00",
	})
	input := []byte("2024-05-28T12:00:00Z message here")
	l, err := p.ParseLogs(input)
	require.NoError(t, err)

	lr := l.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0)
	assert.NotZero(t, lr.Timestamp())
	assert.Equal(t, "message here", lr.Body().Str())
}

func TestPlaintextParser_NonMatching_Kept(t *testing.T) {
	p := newPlaintextParser(t, &PlaintextConfig{
		Regex:           `^MATCH:(?P<body>.+)$`,
		DropNonMatching: false,
	})
	input := []byte("MATCH:this matches\nnot matching\n")
	l, err := p.ParseLogs(input)
	require.NoError(t, err)

	lrs := l.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords()
	assert.Equal(t, 2, lrs.Len())
	assert.Equal(t, "this matches", lrs.At(0).Body().Str())
	assert.Equal(t, "not matching", lrs.At(1).Body().Str())
}

func TestPlaintextParser_NonMatching_Dropped(t *testing.T) {
	p := newPlaintextParser(t, &PlaintextConfig{
		Regex:           `^MATCH:(?P<body>.+)$`,
		DropNonMatching: true,
	})
	input := []byte("MATCH:this matches\nnot matching\n")
	l, err := p.ParseLogs(input)
	require.NoError(t, err)

	lrs := l.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords()
	assert.Equal(t, 1, lrs.Len())
	assert.Equal(t, "this matches", lrs.At(0).Body().Str())
}

func TestPlaintextParser_NoBodyGroup_FullLineAsBody(t *testing.T) {
	p := newPlaintextParser(t, &PlaintextConfig{
		Regex: `^(?P<user>\S+)\s+.+$`,
	})
	fullLine := "alex pts/0 2024-01-01 login"
	l, err := p.ParseLogs([]byte(fullLine))
	require.NoError(t, err)

	lr := l.ResourceLogs().At(0).ScopeLogs().At(0).LogRecords().At(0)
	assert.Equal(t, fullLine, lr.Body().Str())
	v, _ := lr.Attributes().Get("user")
	assert.Equal(t, "alex", v.Str())
}

func TestPlaintextParser_ScopeName(t *testing.T) {
	p := newPlaintextParser(t, nil)
	l, err := p.ParseLogs([]byte("hello"))
	require.NoError(t, err)
	assert.Equal(t, ScopeName, l.ResourceLogs().At(0).ScopeLogs().At(0).Scope().Name())
}
