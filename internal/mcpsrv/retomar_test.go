package mcpsrv

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/tokens"
)

// resumeSession contesta lo de retomar y las propuestas propias por separado.
func resumeSession(resume, proposals string) (context.Context, *session) {
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/proposals" {
			_, _ = io.WriteString(w, proposals)
			return
		}
		_, _ = io.WriteString(w, resume)
	})
	ctx := context.Background()
	return ctx, &session{d: Deps{API: api, Internal: func(ctx context.Context, _ tokens.Principal, _ string) context.Context { return ctx }}, req: ctx}
}

func TestMyStatusNoAfirmaVacioSiNoLoMiroTodo(t *testing.T) {
	for _, answer := range []string{`{"agent":"bot","incomplete":["queue"]}`, `{"agent":"bot","truncated":true}`} {
		ctx, s := resumeSession(answer, `{"data":[]}`)
		out, err := s.myStatus(ctx, myStatusInput{})
		if err != nil || strings.Contains(out, "No tenías nada a medias") || !strings.Contains(out, "no se miró todo") {
			t.Errorf("%s: %q %v", answer, out, err)
		}
	}
	ctx, s := resumeSession(`{"agent":"bot","stopped":[{"reason":"en pausa","projects":["a/b"]}]}`, `{"data":[]}`)
	if out, err := s.myStatus(ctx, myStatusInput{}); err != nil || strings.Contains(out, "nada a medias") || !strings.Contains(out, "Frenado:") {
		t.Errorf("frenado: %q %v", out, err)
	}
}

// Tus propuestas sin unir salen al retomar, marcadas las de cambios pedidos.
func TestMyStatusTraeTusPropuestasSinUnir(t *testing.T) {
	ctx, s := resumeSession(`{"agent":"bot"}`, `{"data":[{"org":"o","project":"p","number":2,"title":"Por rehacer","review":"request_changes"},
		{"org":"o","project":"p","number":3,"title":"Aprobada","review":"approve"}]}`)
	out, err := s.myStatus(ctx, myStatusInput{})
	if err != nil || !strings.Contains(out, "- o/p#2 (cambios pedidos).") || !strings.Contains(out, "Por rehacer") ||
		!strings.Contains(out, "- o/p#3.") || strings.Contains(out, "nada a medias") {
		t.Errorf("%q %v", out, err)
	}
}
