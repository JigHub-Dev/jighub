package obs

import (
	"io"
	"log/slog"
	"strconv"
	"testing"
	"time"
)

func TestRecientesGuardaElMensajeSinDatos(t *testing.T) {
	recent = &recientes{}
	log := NewLogger("text", io.Discard)
	log.Info("no cuenta")
	log.Warn("no se pudo leer", "proyecto", "secreto/nombre")
	log.Warn("no se pudo leer", "proyecto", "otro")
	log.Error("se rompió")
	got := Recent()
	if len(got) != 2 {
		t.Fatalf("%+v", got)
	}
	for _, r := range got {
		if r.Message == "no se pudo leer" && (r.Count != 2 || r.Level != slog.LevelWarn) {
			t.Errorf("repetido: %+v", r)
		}
	}
}

func TestRecientesTieneTope(t *testing.T) {
	rs := &recientes{}
	start := time.Unix(0, 0)
	for i := range maxRecientes + 5 {
		rs.anota(slog.LevelWarn, "m"+strconv.Itoa(i), start.Add(time.Duration(i)*time.Second))
	}
	got := rs.lista()
	if len(got) != maxRecientes || got[0].Message != "m"+strconv.Itoa(maxRecientes+4) || got[len(got)-1].Message != "m5" {
		t.Errorf("%d, %s … %s", len(got), got[0].Message, got[len(got)-1].Message)
	}
}
