package execreceiver

import (
	"bufio"
	"bytes"
	"context"
	"os/exec"
	"sync"
	"time"

	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/receiver"
	"go.opentelemetry.io/otel/metric"
	"go.uber.org/zap"

	"github.com/bantex01/execreceiver/execreceiver/parser"
)

type scriptRunner struct {
	cfg       ScriptConfig
	logger    *zap.Logger
	mConsumer consumer.Metrics
	lConsumer consumer.Logs
	mParser   parser.MetricsParser
	lParser   parser.LogsParser
	stopCh    chan struct{}
	wg        sync.WaitGroup

	execErrors   metric.Int64Counter
	parseErrors  metric.Int64Counter
	execDuration metric.Float64Histogram
}

func newScriptRunner(
	cfg ScriptConfig,
	logger *zap.Logger,
	set receiver.Settings,
	mc consumer.Metrics,
	lc consumer.Logs,
	mp parser.MetricsParser,
	lp parser.LogsParser,
) (*scriptRunner, error) {
	m := set.MeterProvider.Meter("github.com/bantex01/execreceiver")

	execErrs, _ := m.Int64Counter(
		"execreceiver.exec_errors_total",
		metric.WithDescription("Commands that exited non-zero"),
	)
	parseErrs, _ := m.Int64Counter(
		"execreceiver.parse_errors_total",
		metric.WithDescription("Parse failures"),
	)
	execDur, _ := m.Float64Histogram(
		"execreceiver.exec_duration_seconds",
		metric.WithDescription("Command wall-clock execution time"),
		metric.WithUnit("s"),
	)

	return &scriptRunner{
		cfg:          cfg,
		logger:       logger,
		mConsumer:    mc,
		lConsumer:    lc,
		mParser:      mp,
		lParser:      lp,
		stopCh:       make(chan struct{}),
		execErrors:   execErrs,
		parseErrors:  parseErrs,
		execDuration: execDur,
	}, nil
}

func (r *scriptRunner) start() {
	r.wg.Add(1)
	go r.loop()
}

func (r *scriptRunner) stop(ctx context.Context) {
	close(r.stopCh)
	done := make(chan struct{})
	go func() {
		r.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
		r.logger.Warn("runner did not stop before context deadline",
			zap.String("command", r.cfg.Command))
	}
}

func (r *scriptRunner) loop() {
	defer r.wg.Done()

	r.execute()

	ticker := time.NewTicker(r.cfg.Interval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			r.execute()
		case <-r.stopCh:
			return
		}
	}
}

func (r *scriptRunner) execute() {
	ctx, cancel := context.WithTimeout(context.Background(), r.cfg.Timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, r.cfg.Command, r.cfg.Args...)
	configureCmd(cmd)

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	start := time.Now()
	err := cmd.Run()
	elapsed := time.Since(start).Seconds()

	r.execDuration.Record(ctx, elapsed)

	if stderr.Len() > 0 {
		scanner := bufio.NewScanner(&stderr)
		for scanner.Scan() {
			r.logger.Warn("command stderr",
				zap.String("command", r.cfg.Command),
				zap.String("line", scanner.Text()))
		}
	}

	if err != nil {
		killProcess(cmd)
		exitCode := -1
		if cmd.ProcessState != nil {
			exitCode = cmd.ProcessState.ExitCode()
		}
		r.logger.Error("command failed",
			zap.String("command", r.cfg.Command),
			zap.Int("exit_code", exitCode),
			zap.Error(err))
		r.execErrors.Add(ctx, 1)
		return
	}

	if stdout.Len() == 0 {
		r.logger.Debug("command produced no output", zap.String("command", r.cfg.Command))
		return
	}

	r.parse(ctx, stdout.Bytes())
}

func (r *scriptRunner) parse(ctx context.Context, output []byte) {
	switch r.cfg.Output {
	case OutputMetrics:
		if r.mParser == nil || r.mConsumer == nil {
			return
		}
		m, err := r.mParser.ParseMetrics(output)
		if err != nil {
			r.logger.Error("metrics parse failed",
				zap.String("command", r.cfg.Command),
				zap.String("parser", string(r.cfg.Parser)),
				zap.Error(err))
			r.parseErrors.Add(ctx, 1)
			return
		}
		if err := r.mConsumer.ConsumeMetrics(ctx, m); err != nil {
			r.logger.Error("failed to send metrics",
				zap.String("command", r.cfg.Command),
				zap.Error(err))
		}

	case OutputLogs:
		if r.lParser == nil || r.lConsumer == nil {
			return
		}
		l, err := r.lParser.ParseLogs(output)
		if err != nil {
			r.logger.Error("logs parse failed",
				zap.String("command", r.cfg.Command),
				zap.String("parser", string(r.cfg.Parser)),
				zap.Error(err))
			r.parseErrors.Add(ctx, 1)
			return
		}
		if err := r.lConsumer.ConsumeLogs(ctx, l); err != nil {
			r.logger.Error("failed to send logs",
				zap.String("command", r.cfg.Command),
				zap.Error(err))
		}
	}
}
