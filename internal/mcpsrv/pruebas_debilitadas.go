package mcpsrv

// weakened_tests: las pruebas que un @N dejó más flojas, como `jh cambio pruebas`. Lo decide /api/v1.

import (
	"context"
	"errors"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/enclaro"
)

func registerWeakened(srv *mcp.Server, s *session) {
	add(srv, "weakened_tests", "Pruebas debilitadas", "De un @N: pruebas borradas, saltadas, con menos comprobaciones o casos, o puestas a correr solas. No bloquea.", true, s.weakenedTests)
}

func (s *session) weakenedTests(ctx context.Context, in shippedInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if in.Change == 0 {
		return "", errors.New("«change» es el N del cambio @N")
	}
	var d struct {
		Warnings []struct {
			Kind       string `json:"kind"`
			Path       string `json:"path"`
			Test       string `json:"test"`
			Line       int    `json:"line"`
			LineBefore int    `json:"line_before"`
			Before     int    `json:"before"`
			After      int    `json:"after"`
		} `json:"warnings"`
		NewTests int `json:"new_tests"`
	}
	n := strconv.FormatUint(in.Change, 10)
	if err := s.get(ctx, base+"/changes/"+n+"/weakened-tests", &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(d.Warnings) == 0 {
		t.line("@%s: ninguna prueba debilitada. Pruebas nuevas: %d.", n, d.NewTests)
		return t.finish(), nil
	}
	t.line("@%s: pruebas debilitadas: %d. Pruebas nuevas: %d.", n, len(d.Warnings), d.NewTests)
	t.foreign(func() {
		for _, x := range d.Warnings {
			at := t.path(x.Path)
			switch {
			case x.Line > 0:
				at += ":" + strconv.Itoa(x.Line)
			case x.LineBefore > 0:
				at += " (antes en la línea " + strconv.Itoa(x.LineBefore) + ")"
			}
			t.line("- %s: %s · %s", enclaro.PruebaDebilitada(x.Kind, x.Before, x.After), at, t.inline(x.Test, 200))
		}
	})
	return t.finish(), nil
}
