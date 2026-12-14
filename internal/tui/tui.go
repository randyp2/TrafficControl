// Package tui presents a live dashboard and runtime controls for traffic scenarios.
package tui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/term"
	"github.com/randyp2/trafficcontrol/internal/engine"
	"github.com/randyp2/trafficcontrol/internal/scenario"
)

// Run executes a scenario in a full-screen dashboard and prints a plain summary
// after the terminal is restored. It requires terminal stdin and stdout.
func Run(ctx context.Context, s scenario.Scenario) error {
	if !term.IsTerminal(os.Stdin.Fd()) || !term.IsTerminal(os.Stdout.Fd()) || os.Getenv("TERM") == "dumb" {
		return errors.New("--tui requires an interactive terminal; omit --tui for plain console output")
	}
	return run(ctx, s, os.Stdin, os.Stdout)
}

func run(ctx context.Context, s scenario.Scenario, input io.Reader, output io.Writer, options ...tea.ProgramOption) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	r := newReporter()
	controller := engine.NewController()
	finished := make(chan runResult, 1)
	workerDone := make(chan struct{})
	m := newModel(s, r, cancel, finished, os.Getenv("NO_COLOR") == "", asciiTerminal())
	m.controller, m.ctx = controller, ctx
	opts := []tea.ProgramOption{tea.WithInput(input), tea.WithOutput(output)}
	if os.Getenv("NO_COLOR") != "" {
		opts = append(opts, tea.WithColorProfile(colorprofile.ASCII))
	}
	opts = append(opts, options...)
	program := tea.NewProgram(m, opts...)
	var engineErr error
	go func() {
		defer close(workerDone)
		engineErr = engine.Run(ctx, s, r, nil, controller)
		finished <- runResult{err: engineErr, at: time.Now(), canceled: ctx.Err() != nil}
	}()
	_, uiErr := program.Run()
	cancel()
	<-workerDone
	m.collect()
	writeSummary(output, m)
	if engineErr != nil {
		return engineErr
	}
	if uiErr != nil && !errors.Is(uiErr, tea.ErrInterrupted) {
		return fmt.Errorf("dashboard: %w", uiErr)
	}
	return nil
}

func asciiTerminal() bool {
	if os.Getenv("TRAFFICCONTROL_ASCII") == "1" {
		return true
	}
	for _, name := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		if locale := os.Getenv(name); locale != "" {
			return !strings.Contains(strings.ToUpper(locale), "UTF-8") && !strings.Contains(strings.ToUpper(locale), "UTF8")
		}
	}
	return false
}

func writeSummary(output io.Writer, m *model) {
	fmt.Fprintln(output, "\nTrafficControl summary:", clean(m.scenario.Name))
	for _, stream := range m.streams {
		s := stream.snapshot
		fmt.Fprintf(output, "  %s: status=%s generated=%d sent=%d intentional_drops=%d bytes=%d\n",
			clean(s.Name), s.Status, s.PacketsGenerated, s.PacketsSent, s.PacketsDropped, s.BytesSent)
	}
}
