package cli

import (
	"context"

	"os"
	"strings"

	"github.com/agensfield/fulla/internal/fault"
)

// confirm accepts routine authority only. Fingerprints and scoped destructive
// acknowledgements remain explicit command inputs, never implied by --yes.
func (a *App) confirm(p invocation, prompt string) error {
	if p.has("yes") {
		return nil
	}
	if p.has("json") || p.has("non-interactive") {
		return fault.Interaction("routine confirmation requires --yes")
	}
	_, err := withTerminal("routine confirmation requires a controlling terminal; provide --yes for noninteractive operation", func(ctx context.Context, tty *os.File) ([]byte, error) {
		answer, err := terminalLine(ctx, tty, prompt)
		if err != nil {
			return nil, err
		}
		switch strings.ToLower(strings.TrimSpace(string(answer))) {
		case "y", "yes":
			return nil, nil
		case "", "n", "no":
			return nil, fault.New("input.cancelled", "operation cancelled; no changes applied")
		default:
			return nil, fault.Usage("answer yes or no")
		}
	})
	return err
}
