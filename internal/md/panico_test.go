package md

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"jighub/internal/pintor"
)

// Un pánico fuera de la petición no tumba el servidor, deja su traza y quien esperaba recibe «ocupado».
func TestElPanicoDeUnReadmeQuedaAnotado(t *testing.T) {
	var log bytes.Buffer
	old := slog.Default()
	t.Cleanup(func() { slog.SetDefault(old) })
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	out, err := withinWait(context.Background(), func(context.Context) (string, error) { panic("roto") })
	if out != "" || !errors.Is(err, pintor.ErrBusy) {
		t.Fatalf("%q %v", out, err)
	}
	for _, want := range []string{"md.readme", "roto", "pila="} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("falta %q en %s", want, log.String())
		}
	}
}
