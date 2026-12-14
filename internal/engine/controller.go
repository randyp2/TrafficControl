package engine

import (
	"context"
	"errors"
	"fmt"

	"github.com/randyp2/trafficcontrol/internal/scenario"
)

// Controller submits runtime changes to one Run invocation. Create a new
// controller for each run; Apply may be called concurrently.
type Controller struct {
	commands chan Command
	done     chan struct{}
}

// Command carries a control request created by Controller.Apply. Run routes it
// to the selected stream, where it is serialized with scheduled events.
type Command struct {
	ctx   context.Context
	event scenario.Event
	reply chan commandResult
}

type commandResult struct {
	snapshot StreamSnapshot
	err      error
}

// NewController creates a runtime controller to pass to Run.
func NewController() *Controller {
	return &Controller{commands: make(chan Command), done: make(chan struct{})}
}

// Apply waits until a stream applies or rejects a request. Only pause, resume,
// and set_rate are supported. The returned snapshot is the stream's confirmed
// state; later scheduled events may change it again. At is ignored.
func (c *Controller) Apply(ctx context.Context, event scenario.Event) (StreamSnapshot, error) {
	if err := validateCommand(event); err != nil {
		return StreamSnapshot{}, err
	}
	command := Command{ctx: ctx, event: event, reply: make(chan commandResult, 1)}
	select {
	case <-ctx.Done():
		return StreamSnapshot{}, ctx.Err()
	case <-c.done:
		return StreamSnapshot{}, errors.New("scenario has finished")
	case c.commands <- command:
	}
	select {
	case result := <-command.reply:
		return result.snapshot, result.err
	case <-ctx.Done():
		return StreamSnapshot{}, ctx.Err()
	case <-c.done:
		return StreamSnapshot{}, errors.New("scenario has finished")
	}
}

func validateCommand(event scenario.Event) error {
	switch event.Action {
	case scenario.ActionPause, scenario.ActionResume:
		return nil
	case scenario.ActionSetRate:
		_, err := intervalForRate(event.Rate)
		return err
	default:
		return fmt.Errorf("unsupported manual action %q", event.Action)
	}
}

// dispatchCommand waits outside the coordinator so a blocked TCP write cannot
// prevent readiness, other commands, or shutdown from being processed.
func dispatchCommand(request Command, streamCtx context.Context, commands chan<- Command) {
	command := Command{ctx: request.ctx, event: request.event, reply: make(chan commandResult, 1)}
	var result commandResult
	select {
	case commands <- command:
		select {
		case result = <-command.reply:
		case <-request.ctx.Done():
			result.err = request.ctx.Err()
		case <-streamCtx.Done():
			result.err = fmt.Errorf("stream %q has stopped", request.event.Stream)
		}
	case <-request.ctx.Done():
		result.err = request.ctx.Err()
	case <-streamCtx.Done():
		result.err = fmt.Errorf("stream %q has stopped", request.event.Stream)
	}
	request.reply <- result
}
