package vrevision

import (
	"context"
	"strings"
	"testing"
	"time"

	"jighub/internal/issues"
	"jighub/internal/panorama"
	"jighub/internal/web/vistas/vbase"
)

// Una sola tarea va en singular, y entre «Preguntó» y la hora hay un espacio.
func TestTextosDelEnjambre(t *testing.T) {
	if got := orgSwarmWorking(context.Background(), panorama.Project{Taken: 1}); !strings.Contains(got, "cola: 1 tomada, 0 esperando") {
		t.Errorf("cola: %q", got)
	}
	var b strings.Builder
	if err := vbase.QuestionWaiting("/a/b", "/a/b", vbase.QuestionRow{Question: issues.Question{CreatedAt: time.Now(), ExpiresAt: time.Now()}}).Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "Preguntó <time") {
		t.Errorf("pregunta: %q", b.String())
	}
}
