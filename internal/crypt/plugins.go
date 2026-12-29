package crypt

import (
	"errors"
	"os"
	"os/exec"
	"strings"

	"filippo.io/age"
	"github.com/agensfield/fulla/internal/fault"
)

func identityFailure(err error) error {
	var problem *fault.Error
	if errors.As(err, &problem) && (problem.Code == "interaction.required" || strings.HasPrefix(problem.Code, "plugin.") || strings.HasPrefix(problem.Code, "identity.unlock_")) {
		return problem
	}
	var lookup *exec.Error
	if !errors.As(err, &lookup) || !strings.HasPrefix(lookup.Name, "age-plugin-") {
		return nil
	}
	code := "plugin.unavailable"
	if errors.Is(lookup.Err, exec.ErrNotFound) {
		code = "plugin.missing"
	}
	result := fault.New(code, "required age plugin executable is unavailable; install it explicitly before retrying")
	result.Details["plugin"] = strings.TrimPrefix(lookup.Name, "age-plugin-")
	result.Details["executable"] = lookup.Name
	return result
}

func rejectPluginDebug(identities []age.Identity, recipients []age.Recipient) error {
	if os.Getenv("AGEDEBUG") != "plugin" {
		return nil
	}
	present := false
	for _, id := range identities {
		if _, ok := pluginName(id); ok {
			present = true
		}
	}
	for _, recipient := range recipients {
		if _, ok := pluginName(recipient); ok {
			present = true
		}
	}
	if present {
		return fault.New("plugin.debug_forbidden", "AGEDEBUG=plugin exposes key material; unset it before using age plugins")
	}
	return nil
}
