package xo

import (
	"context"
	"io"
	"os"
	"time"

	"github.com/getsentry/sentry-go"
	otlp "go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
)

// Config is used to configure xo.
type Config struct {
	// The Sentry DSN.
	SentryDSN string

	// The Sentry release (e.g. "app@1.2.3").
	//
	// Default: Derived by the Sentry SDK from the environment, the build info
	// or the Git repository in the working directory.
	SentryRelease string

	// The OTLP endpoint URL.
	OTLPEndpointURL string

	// The trace service name.
	TraceServiceName string

	// ReportOutput for writing errors.
	//
	// Default: os.Stderr.
	ReportOutput io.Writer

	// The debug config.
	DebugConfig DebugConfig
}

// Auto will automatically install logging, reporting and tracing components.
// The returned function should be deferred to ensure flushing. It also reports
// a panic on its way out and lets it continue afterwards. For that, it must be
// deferred directly, as in "defer xo.Auto(config)()".
func Auto(config Config) func() {
	// check if development
	if Devel {
		Debug(config.DebugConfig)
		return func() {}
	}

	// ensure report output
	if config.ReportOutput == nil {
		config.ReportOutput = os.Stderr
	}

	// check sentry dsn
	if config.SentryDSN == "" {
		Panic(F("missing required sentry dsn"))
	}

	// prepare debugger
	debugger := NewDebugger(DebugConfig{
		ReportOutput: config.ReportOutput,
	})

	// init sentry
	err := sentry.Init(sentry.ClientOptions{
		Dsn:          config.SentryDSN,
		Release:      config.SentryRelease,
		Integrations: FilterSentryIntegrations("ContextifyFrames"),
		BeforeSend: func(event *sentry.Event, hint *sentry.EventHint) *sentry.Event {
			// check event silent tag
			if event.Tags["xo:silent"] == "true" {
				delete(event.Tags, "xo:silent")
			} else {
				debugger.Report(event)
			}

			return event
		},
	})
	if err != nil {
		Panic(err)
	}

	// install OTLP if provided
	revertTracing := func() {}
	if config.OTLPEndpointURL != "" {
		exporter, err := otlp.New(context.Background(), otlp.WithEndpointURL(config.OTLPEndpointURL))
		if err != nil {
			Capture(err)
		} else {
			revertTracing = HookTracing(exporter, config.TraceServiceName, true)
		}
	}

	return func() {
		// report panics, not using Recover as the built-in function only works if
		// called by the deferred function itself
		val := recover()
		if val != nil {
			Capture(recovered(val))
		}

		// flush sentry
		sentry.Flush(time.Second)

		// revert tracing (also flushes batched spans)
		revertTracing()

		// continue panic, as the process would otherwise exit successfully
		if val != nil {
			panic(val)
		}
	}
}
