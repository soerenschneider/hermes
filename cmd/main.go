package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/soerenschneider/hermes/internal"
	"github.com/soerenschneider/hermes/internal/config"
	"github.com/soerenschneider/hermes/internal/events"
	"github.com/soerenschneider/hermes/internal/metrics"
	"github.com/soerenschneider/hermes/internal/notification"
	"github.com/soerenschneider/hermes/internal/queue"
	"github.com/soerenschneider/hermes/internal/validation"
)

const (
	defaultConfigFile = "/etc/hermes.yaml"
	dispatcherWorkers = 10
	shutdownTimeout   = 30 * time.Second
)

var (
	configFile   string
	printVersion bool
	debug        bool
)

type Deps struct {
	conf config.Config

	queue  queue.Queue
	cortex *notification.NotificationDispatcher

	eventSources []events.EventSource
}

func main() {
	log.Info().Msgf("Starting hermes, version %s (%s)", internal.BuildVersion, internal.CommitHash)

	// parse flags
	parseFlags()
	if printVersion { // abusing bool as subcmd
		_, _ = fmt.Fprintln(os.Stdout, internal.BuildVersion)
		os.Exit(0)
	}

	if debug {
		zerolog.SetGlobalLevel(zerolog.DebugLevel)
	} else {
		zerolog.SetGlobalLevel(zerolog.InfoLevel)
	}

	// parse config
	conf, err := config.Read(configFile)
	if err != nil {
		log.Fatal().Err(err).Msg("could not read config")
	}
	log.Info().Msg("Read config")

	if err := validation.Validate(conf); err != nil {
		log.Fatal().Err(err).Msg("invalid config")
	}
	log.Info().Msg("Validation passed successfully")

	// build deps
	deps := &Deps{}
	deps.conf = *conf

	deps.queue, err = deps.buildQueue(conf)
	if err != nil {
		log.Fatal().Err(err).Msg("could not build queue")
	}

	deps.cortex, err = deps.buildCortex(conf)
	if err != nil {
		log.Fatal().Err(err).Msg("could not build cortex")
	}

	log.Info().Msg("Building event sources")
	deps.eventSources, err = buildEventSources(conf)
	if err != nil {
		log.Fatal().Err(err).Msg("could not build event sources")
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	err = run(ctx, deps)
	stop()
	if err != nil {
		os.Exit(1)
	}
}

// errSourceFailed marks an event source that failed to start or stopped unexpectedly.
var errSourceFailed = errors.New("event source failed")

// run starts all components and shuts them down when ctx is cancelled. If an event source
// fails, it shuts down the others as well and returns the error, so hermes exits non-zero
// instead of running without one of its inputs.
func run(parent context.Context, deps *Deps) error {
	ctx, cancel := context.WithCancelCause(parent)
	defer cancel(nil)

	deps.cortex.Start(dispatcherWorkers)

	var sources sync.WaitGroup
	for _, eventSource := range deps.eventSources {
		sources.Add(1)
		go func() {
			defer sources.Done()
			err := eventSource.Listen(ctx, deps.cortex)
			if ctx.Err() != nil {
				return // shutting down
			}
			if err == nil {
				err = errors.New("stopped unexpectedly")
			}
			cancel(fmt.Errorf("%w: %T: %w", errSourceFailed, eventSource, err))
		}()
	}

	if len(deps.conf.MetricsAddr) > 0 {
		go metrics.StartServer(deps.conf.MetricsAddr)
	}

	<-ctx.Done()
	failure := context.Cause(ctx)
	if !errors.Is(failure, errSourceFailed) {
		failure = nil
		log.Info().Msg("Caught signal, shutting down gracefully")
	} else {
		log.Error().Err(failure).Msg("Shutting down")
	}

	// order matters: sources first, so nothing calls the dispatcher anymore, then the
	// dispatcher, which writes undelivered notifications to the queue, then the queue
	sources.Wait()
	log.Info().Msg("Event sources stopped")

	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancelShutdown()
	if err := deps.cortex.Shutdown(shutdownCtx); err != nil {
		log.Error().Err(err).Msg("could not shut down dispatcher cleanly")
	}

	if err := deps.queue.Close(); err != nil {
		log.Error().Err(err).Msg("could not close queue")
	}
	log.Info().Msg("All components shut down, bye!")
	return failure
}

func parseFlags() {
	flag.StringVar(&configFile, "config", defaultConfigFile, fmt.Sprintf("Path to the config file (default %s)", defaultConfigFile))
	flag.BoolVar(&printVersion, "version", false, "Print printVersion and exit")
	flag.BoolVar(&debug, "debug", false, "Print debug information")
	flag.Parse()
}
