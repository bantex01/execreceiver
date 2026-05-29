package execreceiver

import (
	"context"
	"fmt"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/receiver"
	"go.uber.org/zap"

	"github.com/bantex01/execreceiver/execreceiver/parser"
)

type execReceiver struct {
	cfg       *Config
	logger    *zap.Logger
	settings  receiver.Settings
	mConsumer consumer.Metrics
	lConsumer consumer.Logs
	runners   []*scriptRunner
}

func newExecReceiver(set receiver.Settings, cfg *Config, mc consumer.Metrics, lc consumer.Logs) *execReceiver {
	return &execReceiver{
		cfg:       cfg,
		logger:    set.Logger,
		settings:  set,
		mConsumer: mc,
		lConsumer: lc,
	}
}

func (r *execReceiver) Start(_ context.Context, _ component.Host) error {
	for i := range r.cfg.Scripts {
		sc := r.cfg.Scripts[i]

		if sc.Output == OutputMetrics && r.mConsumer == nil {
			continue
		}
		if sc.Output == OutputLogs && r.lConsumer == nil {
			continue
		}

		var (
			mp  parser.MetricsParser
			lp  parser.LogsParser
			err error
		)

		switch sc.Parser {
		case ParserGraphite:
			mp, err = parser.NewGraphiteParser(sc.Graphite, r.logger)
		case ParserPrometheus:
			mp, err = parser.NewPrometheusParser(sc.Prometheus, r.logger)
		case ParserJSONMetrics:
			mp, err = parser.NewJSONMetricsParser(sc.JSONMetrics, r.logger)
		case ParserJSONLogs:
			lp, err = parser.NewJSONLogsParser(sc.JSONLogs, r.logger)
		case ParserPlaintext:
			lp, err = parser.NewPlaintextParser(sc.Plaintext, r.logger)
		case ParserLogfmt:
			lp, err = parser.NewLogfmtParser(sc.Logfmt, r.logger)
		default:
			return fmt.Errorf("unknown parser %q", sc.Parser)
		}

		if err != nil {
			return fmt.Errorf("script %q: failed to create parser: %w", sc.Command, err)
		}

		runner, err := newScriptRunner(sc, r.logger, r.settings, r.mConsumer, r.lConsumer, mp, lp)
		if err != nil {
			return fmt.Errorf("script %q: failed to create runner: %w", sc.Command, err)
		}
		r.runners = append(r.runners, runner)
		runner.start()
	}
	return nil
}

func (r *execReceiver) Shutdown(ctx context.Context) error {
	for _, runner := range r.runners {
		runner.stop(ctx)
	}
	return nil
}
