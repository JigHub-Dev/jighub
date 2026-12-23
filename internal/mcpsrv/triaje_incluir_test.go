package mcpsrv

import (
	"net/http"
	"strings"
	"testing"
)

func TestTriageQueueIncluirSinHito(t *testing.T) {
	var seen string
	ctx, s := codeSession(http.StatusOK, `{"data":[]}`, &seen)
	got, err := s.triageQueue(ctx, triageInput{Project: "a/b", Include: "sin-hito"})
	if err != nil || !strings.Contains(got, "Sin hito:") || strings.Contains(got, "Sin responsable:") || !strings.Contains(seen, "sin%3Ahito") {
		t.Fatalf("%v %q\n%s", err, seen, got)
	}
	got, err = s.triageQueue(ctx, triageInput{Project: "a/b", Queue: "sin-responsable"})
	if err != nil || !strings.Contains(got, "Sin responsable:") || strings.Contains(got, "Sin responder:") {
		t.Errorf("%v\n%s", err, got)
	}
	if _, err := s.triageQueue(ctx, triageInput{Project: "a/b", Include: "otra"}); err == nil {
		t.Error("include desconocido debe fallar")
	}
}
