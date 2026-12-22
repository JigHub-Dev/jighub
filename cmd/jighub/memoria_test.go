package main

import (
	"bytes"
	"log/slog"
	"testing"
)

func TestAvisarPocaMemoria(t *testing.T) {
	var registro bytes.Buffer
	anterior := slog.Default()
	t.Cleanup(func() { slog.SetDefault(anterior) })
	slog.SetDefault(slog.New(slog.NewTextHandler(&registro, nil)))
	for _, c := range []struct {
		limite int64
		avisa  bool
	}{
		{0, false}, // sin límite o fuera de Linux
		{512 << 20, true},
		{memoriaMinima - 1, true},
		{memoriaMinima, false},
		{1 << 30, false},
	} {
		registro.Reset()
		avisarPocaMemoria(c.limite)
		if avisó := registro.Len() > 0; avisó != c.avisa {
			t.Errorf("límite %d: avisó=%v, se esperaba %v (%s)", c.limite, avisó, c.avisa, registro.String())
		}
	}
}
