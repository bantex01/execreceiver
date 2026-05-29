package execreceiver

import (
	"context"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/receiver"

	"github.com/bantex01/execreceiver/execreceiver/internal/metadata"
)

const (
	defaultInterval = 60e9  // 60s in nanoseconds
	defaultTimeout  = 30e9  // 30s in nanoseconds
)

// NewFactory creates the execreceiver component factory.
func NewFactory() receiver.Factory {
	return receiver.NewFactory(
		metadata.Type,
		createDefaultConfig,
		receiver.WithMetrics(createMetricsReceiver, metadata.MetricsStability),
		receiver.WithLogs(createLogsReceiver, metadata.LogsStability),
	)
}

func createDefaultConfig() component.Config {
	return &Config{}
}

// createMetricsReceiver creates a receiver that runs scripts with output=metrics.
func createMetricsReceiver(
	_ context.Context,
	set receiver.Settings,
	cfg component.Config,
	next consumer.Metrics,
) (receiver.Metrics, error) {
	rCfg := cfg.(*Config)
	return newExecReceiver(set, rCfg, next, nil), nil
}

// createLogsReceiver creates a receiver that runs scripts with output=logs.
func createLogsReceiver(
	_ context.Context,
	set receiver.Settings,
	cfg component.Config,
	next consumer.Logs,
) (receiver.Logs, error) {
	rCfg := cfg.(*Config)
	return newExecReceiver(set, rCfg, nil, next), nil
}
