package main

import (
	"context"
	"encoding/base64"
	"io"
	"strings"
	"testing"

	"jighub/internal/config"
)

// Lo que se rechaza antes de tocar la base: por eso no hace falta una.
func TestRotarSecretoRechaza(t *testing.T) {
	a := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("a", 32)))
	for nombre, c := range map[string]struct {
		actual, nueva, dice string
		args                []string
	}{
		"sin clave nueva":            {a, "", "uso:", nil},
		"argumento desconocido":      {a, a, "uso:", []string{"--ya"}},
		"clave actual en un archivo": {"", a, "secret.key", nil},
		"clave nueva corta":          {a, "Y29ydGE=", "no vale", nil},
		"la misma clave":             {a, a, "es la misma", nil},
	} {
		err := adminRotarSecreto(context.Background(), config.Config{SecretKey: c.actual, DataDir: t.TempDir()}, nil, c.args, c.nueva, io.Discard)
		if err == nil || !strings.Contains(err.Error(), c.dice) || strings.Contains(err.Error(), a) {
			t.Errorf("%s: %v", nombre, err)
		}
	}
}
