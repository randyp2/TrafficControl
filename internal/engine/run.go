package engine

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/randyp2/trafficcontrol/internal/scenario"
)

// Run executes all streams and scheduled events. A nil debugLogger disables
// diagnostics; a nil controller disables runtime commands.
func Run(
	ctx context.Context,
	s scenario.Scenario,
	reporter Reporter,
	debugLogger *log.Logger,
	controller *Controller,
) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var commands <-chan Command
	if controller != nil {
		commands = controller.commands
		defer close(controller.done)
	}

	streamCount := len(s.Streams)
	// Bidirectional channel to read and write results to
	// Initialize with buffer size so writer threads don't block
	results := make(chan error, streamCount)

	// ready connections
	ready := make(chan struct{}, streamCount)
	// start timers for streams to use
	starts := make(chan time.Time, streamCount)

	// evenChannels maps a stream name onto an event channel
	eventChannels := make(
		map[string]chan scenario.Event,
		len(s.Streams),
	)
	stopStreams := make(map[string]context.CancelCauseFunc, len(s.Streams))
	commandChannels := make(map[string]chan Command, streamCount)
	streamContexts := make(map[string]context.Context, streamCount)

	for _, stream := range s.Streams {
		eventChannels[stream.Name] = make(
			chan scenario.Event,
			len(s.Events),
		)
	}

	for _, stream := range s.Streams {
		events := eventChannels[stream.Name]
		streamCtx, stop := context.WithCancelCause(ctx)
		stopStreams[stream.Name] = stop
		streamContexts[stream.Name] = streamCtx
		streamCommands := make(chan Command)
		commandChannels[stream.Name] = streamCommands

		go func(
			stream scenario.Stream,
			events <-chan scenario.Event,
		) {
			defer stop(nil)

			results <- RunStream(
				streamCtx,
				stream,
				events,
				reporter,
				ready,
				starts,
				streamCommands,
			)
		}(stream, events)
	}

	readyCount := 0
	completedCount := 0
	var firstErr error

	for completedCount < streamCount {
		select {
		case command := <-commands:
			streamCtx, exists := streamContexts[command.event.Stream]
			switch {
			case !exists:
				command.reply <- commandResult{err: fmt.Errorf("unknown stream %q", command.event.Stream)}
			case ctx.Err() != nil:
				command.reply <- commandResult{err: ctx.Err()}
			case readyCount != streamCount:
				command.reply <- commandResult{err: fmt.Errorf("streams are still connecting")}
			default:
				go dispatchCommand(command, streamCtx, commandChannels[command.event.Stream])
			}
		case <-ready:
			readyCount++

			if readyCount == streamCount && ctx.Err() == nil {
				start := time.Now()

				for range s.Streams {
					starts <- start
				}

				go scheduleEvents(
					ctx,
					start,
					s.Events,
					eventChannels,
					debugLogger,
					stopStreams,
				)
			}
		case err := <-results:
			completedCount++

			if err != nil && firstErr == nil {
				firstErr = err
				cancel()
			}
		}

	}

	return firstErr
}
