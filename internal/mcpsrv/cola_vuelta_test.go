package mcpsrv

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/tokens"
)

// El historial enseña las reversiones junto a los intentos, también cuando no hay ningún intento anotado.
func TestQueueHistoryShowsReverts(t *testing.T) {
	ctx := context.Background()
	fake := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[],"next_cursor":null,"reverted":[{"tx":3,"revert_tx":4,"agent":"zzagente","why":"zzporque","tests":["TestSalida"]}],"reverted_total":1}`)
	})
	s := &session{d: Deps{API: fake, Internal: func(ctx context.Context, _ tokens.Principal, _ string) context.Context { return ctx }}, req: ctx}
	got, err := s.queueHistory(ctx, queueHistoryInput{Project: "a/b", Number: 1})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Cambio @3, de zzagente: revertido en @4", "zzporque", "TestSalida"} {
		if !strings.Contains(got, want) {
			t.Errorf("falta %q en:\n%s", want, got)
		}
	}
}
