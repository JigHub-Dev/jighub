package mcpsrv

import (
	"context"
	"strings"
	"testing"
	"time"
)

// Lo que lleva hecho quien tiene un issue es texto ajeno: va dentro del bloque marcado.
func TestQueueEntryMarksWhatTheHolderWrote(t *testing.T) {
	until := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	out := newText(context.Background(), textInput{})
	out.queueEntry(&queueEntry{Priority: "alta", Agent: "bot", ExpiresAt: &until, Tries: 1, Saved: &queueSaved{Remaining: "las pruebas"}})
	got := out.finish()
	open, shut := strings.Index(got, "INICIO DEL TEXTO AJENO"), strings.Index(got, "FIN DEL TEXTO AJENO")
	saved := strings.Index(got, "falta: las pruebas")
	if open < 0 || saved < open || shut < saved || !strings.Contains(got, "lo tiene bot") || !strings.Contains(got, "intentos sin éxito: 1") {
		t.Fatalf("salida: %s", got)
	}
	empty := newText(context.Background(), textInput{})
	empty.queueEntry(nil)
	if s := empty.finish(); strings.Contains(s, "cola") {
		t.Fatalf("fuera de la cola no se dice nada: %s", s)
	}
}
