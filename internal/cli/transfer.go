package cli

import (
	"bytes"
	"context"
	"io"
	"os"
	"strconv"
	"strings"

	"filippo.io/age"
	"github.com/agensfield/fulla/internal/crypt"
	"github.com/agensfield/fulla/internal/fault"
)

func passphraseFD(value string) (string, error) {
	fd, err := strconv.Atoi(value)
	if err != nil || fd < 0 || fd == 1 || fd == 2 {
		return "", fault.Usage("passphrase-fd requires an inherited readable descriptor")
	}
	f := os.NewFile(uintptr(fd), "fulla-passphrase")
	if f == nil {
		return "", fault.Usage("invalid passphrase descriptor")
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 4097))
	defer clear(b)
	if err != nil {
		return "", fault.New("input.failed", "could not read passphrase descriptor")
	}
	if len(b) < 20 || len(b) > 4096 {
		return "", fault.New("recovery.weak_passphrase", "recovery passphrase must contain 20 to 4096 bytes")
	}
	return string(b), nil
}

// Validate source selection without reading an identity, descriptor or terminal.
func exportRecipients(p invocation) ([]age.Recipient, error) {
	if p.has("recipient") && (p.has("passphrase-fd") || p.has("passphrase")) {
		return nil, fault.Usage("choose recipient protection or passphrase protection")
	}
	if p.has("passphrase-fd") || p.has("passphrase") {
		value, err := recoveryPassphrase(p, true)
		if err != nil {
			return nil, err
		}
		r, err := age.NewScryptRecipient(value)
		if err != nil {
			return nil, fault.New("recovery.invalid_passphrase", "could not initialize passphrase protection")
		}
		return []age.Recipient{r}, nil
	}
	if !p.has("recipient") {
		return nil, fault.Interaction("export requires --recipient, --passphrase, or --passphrase-fd")
	}
	return crypt.Recipients([]byte(strings.Join(p.Flags["recipient"], "\n")), commandIdentityUI(p))
}

// --passphrase selects terminal input; it never takes a secret argument.
func recoveryPassphrase(p invocation, confirm bool) (string, error) {
	if p.has("passphrase") && p.has("passphrase-fd") {
		return "", fault.Usage("select one passphrase input source")
	}
	if p.has("passphrase-fd") {
		return passphraseFD(p.value("passphrase-fd"))
	}
	if p.has("json") || p.has("non-interactive") {
		return "", fault.Interaction("terminal passphrase input is unavailable in machine mode; use --passphrase-fd")
	}
	value, err := withTerminal("recovery passphrase requires a controlling terminal", func(ctx context.Context, tty *os.File) ([]byte, error) {
		first, err := terminalLine(ctx, tty, "recovery passphrase (20-4096 bytes, hidden): ")
		if err != nil {
			clear(first)
			return nil, err
		}
		if len(first) < 20 || len(first) > 4096 {
			clear(first)
			return nil, fault.New("recovery.weak_passphrase", "recovery passphrase must contain 20 to 4096 bytes")
		}
		if confirm {
			second, err := terminalLine(ctx, tty, "confirm recovery passphrase (hidden): ")
			defer clear(second)
			if err != nil {
				clear(first)
				return nil, err
			}
			if !bytes.Equal(first, second) {
				clear(first)
				return nil, fault.New("recovery.passphrase_mismatch", "recovery passphrases did not match")
			}
		}
		return first, nil
	})
	defer clear(value)
	return string(value), err
}
