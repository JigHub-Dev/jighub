package mcpsrv

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/tokens"
)

// sesionSobre es una sesión cuya API contesta lo de answers por ruta; las de broken fallan y el resto va vacío.
func sesionSobre(answers map[string]string, broken ...string) *session {
	fake := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		for _, path := range broken {
			if r.URL.Path == path {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = io.WriteString(w, `{"error":{"code":"server_error","message":"No se pudo leer."}}`)
				return
			}
		}
		body := answers[r.URL.Path]
		if body == "" {
			body = `{}`
		}
		_, _ = io.WriteString(w, body)
	})
	ctx := context.Background()
	return &session{d: Deps{API: fake, Internal: func(ctx context.Context, _ tokens.Principal, _ string) context.Context { return ctx }}, req: ctx}
}

func TestLoQueNoSeLeyoNoSeDaPorVacio(t *testing.T) {
	ctx := context.Background()
	const base = "/api/v1/projects/a/b"
	for name, c := range map[string]struct {
		answers map[string]string
		broken  []string
		call    func(s *session) (string, error)
		want    string
		never   string
	}{
		"issue": {
			answers: map[string]string{base + "/issues/1": `{"number":1,"state":"open","incomplete":["lo entregado"]}`},
			call: func(s *session) (string, error) {
				return s.getIssue(ctx, getIssueInput{issueRef: issueRef{Project: "a/b", Number: 1}})
			},
			want: "No se pudo leer lo entregado",
		},
		"propuesta": {
			answers: map[string]string{base + "/proposals/1": `{"number":1,"state":"open","incomplete":["los cambios"]}`},
			call: func(s *session) (string, error) {
				return s.getReview(ctx, reviewInput{Project: "a/b", Proposal: 1, Path: "a.go"})
			},
			want:  "No se pudo leer los cambios",
			never: "no está en la propuesta",
		},
		"lista de propuestas": {
			answers: map[string]string{base + "/proposals": `{"data":[{"number":1,"title":"x","state":"open","incomplete":["las comprobaciones"]}],"next_cursor":null}`},
			call:    func(s *session) (string, error) { return s.listProposals(ctx, listProposalsInput{Project: "a/b"}) },
			want:    "no se pudo leer las comprobaciones",
		},
		"aviso de ruta": {
			answers: map[string]string{base + "/path-intents": `{"intent":{},"others":[],"incomplete":["los avisos de otros"]}`},
			call: func(s *session) (string, error) {
				return s.pathIntent(ctx, pathIntentInput{Project: "a/b", Path: "src"})
			},
			want: "No se pudo leer los avisos de otros",
		},
		"quién soy": {
			answers: map[string]string{"/api/v1/user": `{"handle":"ana","kind":"person","incomplete":["tus organizaciones"]}`},
			call:    func(s *session) (string, error) { return s.myWork(ctx, myWorkInput{}) },
			want:    "no se pudieron leer",
			never:   "Organizaciones: ninguna",
		},
		"corridas": {
			broken: []string{base + "/verification/runs"},
			call:   func(s *session) (string, error) { return s.trunkStatus(ctx, trunkInput{Project: "a/b"}) },
			want:   "Últimas corridas: no se pudieron leer",
		},
		"claves sin saber si se revisan": {
			broken: []string{base + "/secrets/settings"},
			call:   func(s *session) (string, error) { return s.leakedSecrets(ctx, leakedSecretsInput{Project: "a/b"}) },
			want:   "No se pudo mirar si la revisión de claves está encendida",
		},
		"sin saber si se envió SARIF": {
			broken: []string{base + "/reports"},
			call: func(s *session) (string, error) {
				t := newText(ctx, textInput{})
				s.noSARIF(ctx, t, base, 0)
				return t.finish(), nil
			},
			want: "No se pudo mirar si se envió algún SARIF",
		},
	} {
		got, err := c.call(sesionSobre(c.answers, c.broken...))
		if err != nil || !strings.Contains(got, c.want) {
			t.Errorf("%s: falta «%s» (%v):\n%s", name, c.want, err, got)
		}
		if c.never != "" && strings.Contains(got, c.never) {
			t.Errorf("%s: dice «%s»:\n%s", name, c.never, got)
		}
	}
}
