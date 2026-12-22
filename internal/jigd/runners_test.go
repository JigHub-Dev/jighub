package jigd

import (
	"context"
	"errors"
	"testing"
)

// Sin un alcance propio en jig, revocar un runner por red no envía nada (el transporte no tiene ni emisor): nunca pide `all:admin`.
func TestRunnerRevokePorRedNoPideAllAdmin(t *testing.T) {
	err := (&netTransport{}).call(context.Background(), "runner_revoke", map[string]any{"id": "runner:x"}, "1", nil)
	var je *Error
	if !errors.As(err, &je) || je.Code != CodeOutdated {
		t.Fatalf("runner_revoke por red = %v", err)
	}
}
