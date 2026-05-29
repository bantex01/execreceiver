package execreceiver

import (
	"context"
	"testing"
	"time"

	"github.com/bantex01/execreceiver/execreceiver/internal/metadata"
	"github.com/bantex01/execreceiver/execreceiver/parser"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/receiver"
	"go.opentelemetry.io/collector/receiver/receivertest"
)

func nopSettings() receiver.Settings {
	return receivertest.NewNopSettings(metadata.Type)
}

func TestNewFactory(t *testing.T) {
	f := NewFactory()
	assert.NotNil(t, f)
	assert.Equal(t, "exec", f.Type().String())
}

func TestCreateDefaultConfig(t *testing.T) {
	f := NewFactory()
	cfg := f.CreateDefaultConfig()
	require.NotNil(t, cfg)
	_, ok := cfg.(*Config)
	assert.True(t, ok)
}

func TestCreateMetricsReceiver(t *testing.T) {
	f := NewFactory()
	cfg := &Config{
		Scripts: []ScriptConfig{
			{
				Command:  "/bin/echo",
				Interval: 60 * time.Second,
				Timeout:  10 * time.Second,
				Output:   OutputMetrics,
				Parser:   ParserGraphite,
				Graphite: &parser.GraphiteConfig{
					Templates: []string{"measurement"},
				},
			},
		},
	}
	sink := &consumertest.MetricsSink{}
	r, err := f.CreateMetrics(context.Background(), nopSettings(), cfg, sink)
	require.NoError(t, err)
	assert.NotNil(t, r)

	require.NoError(t, r.Start(context.Background(), componenttest.NewNopHost()))
	require.NoError(t, r.Shutdown(context.Background()))
}

func TestCreateLogsReceiver(t *testing.T) {
	f := NewFactory()
	cfg := &Config{}
	sink := &consumertest.LogsSink{}
	r, err := f.CreateLogs(context.Background(), nopSettings(), cfg, sink)
	require.NoError(t, err)
	assert.NotNil(t, r)
}
