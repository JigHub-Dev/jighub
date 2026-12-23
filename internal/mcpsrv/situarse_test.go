package mcpsrv

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"jighub/internal/tokens"
)

func TestGetProjectJuntaLoQueHayQueSaber(t *testing.T) {
	var seen []string
	s, ctx := conversationAPI(map[string]string{
		"GET /api/v1/projects/a/b": `{"org":"a","slug":"b","name":"Tienda","description":"Vende pan","visibility":"private","role":"developer",` +
			`"can":["project.read","project.land"],"sections":{"issues":true,"wiki":false}}`,
		"GET /api/v1/projects/a/b/trunk":             `{"tip":9,"green":7,"status":"red","incident":true,"unverified":2,"agents_working":3}`,
		"GET /api/v1/projects/a/b/verification":      `{"incident":{"id":4,"summary":"Falla el cobro","suspects":[8],"responsible_agent":"bot"}}`,
		"GET /api/v1/projects/a/b/land-status":       `{"can_land":false,"reasons":[{"reason":"Fuera de horario."}],"freezes":[{"trunk":"","ends_at":"2030-01-01T00:00:00Z","reason":"cierre de año","active":true}]}`,
		"GET /api/v1/projects/a/b/rules":             `{"effective":{"require_review":true,"max_token_days":7}}`,
		"GET /api/v1/projects/a/b/contributing":      `{"proposals_who":"humanos","requires_accepted_issue":true,"files":[{"key":"guia"}]}`,
		"GET /api/v1/projects/a/b/protected-markers": `{"patterns":["v*"]}`,
		"GET /api/v1/projects/a/b/tree": `{"entries":[{"path":"CLAUDE.md","kind":"file"},{"path":"README.md","kind":"file"},` +
			`{"path":"jig.toml","kind":"file"},{"path":"main.go","kind":"file"},{"path":"contributing","kind":"dir"}]}`,
		"GET /api/v1/projects/a/b/issues":    `{"data":[{"state":"open"},{"state":"open"}],"next_cursor":null}`,
		"GET /api/v1/projects/a/b/proposals": `{"data":[{"state":"open"}]}`,
		"GET /api/v1/projects/a/b/questions": `{"data":[{"state":"waiting"},{"state":"answered"}]}`,
	}, &seen)
	got, err := s.getProject(ctx, getProjectInput{Project: "a/b"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Congelación de todo el proyecto: rige ahora", "a/b (private [privado]) · tu rol: developer", "Nombre: Tienda", "Tronco @9 rojo", "Último verde: @7", "Incidente #4 abierto",
		"Falla el cobro", "Entrar cambios ahora: no", "Fuera de horario.", "Revisión exigida por las reglas", "más de 7 días",
		"Quién puede proponer: humanos; una propuesta necesita", "v*", "read_file): CLAUDE.md, README.md, jig.toml.", "zonas protegidas",
		"2 issues, 1 propuesta, 1 pregunta sin responder", "ahora no puedes entrar (arriba"} {
		if !strings.Contains(got, want) {
			t.Errorf("falta %q en:\n%s", want, got)
		}
	}
	if strings.Contains(got, "Sin datos") {
		t.Errorf("sobra:\n%s", got)
	}
	// Sin project.settings no se piden los ajustes de revisión.
	if slices.ContainsFunc(seen, func(x string) bool { return strings.Contains(x, "/proposals/settings") }) {
		t.Errorf("pidió los ajustes sin permiso: %v", seen)
	}
}

// Lo que se niega se omite y se nombra; lo demás sale.
func TestGetProjectConPartesNegadas(t *testing.T) {
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/projects/a/b":
			_, _ = io.WriteString(w, `{"org":"a","slug":"b","name":"Tienda","visibility":"public","can":["project.read"]}`)
		case "/api/v1/projects/a/b/trunk":
			_, _ = io.WriteString(w, `{"tip":3,"green":3,"status":"green"}`)
		default:
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"error":{"code":"forbidden","message":"No."}}`)
		}
	})
	ctx := context.Background()
	s := &session{d: Deps{API: api, Internal: func(ctx context.Context, _ tokens.Principal, _ string) context.Context { return ctx }}, req: ctx}
	got, err := s.getProject(ctx, getProjectInput{Project: "a/b"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"tu rol: ninguno", "Tronco @3 verde", "Sin datos (se negó o falló): si puedes entrar cambios, las reglas", "las preguntas, los archivos de la raíz."} {
		if !strings.Contains(got, want) {
			t.Errorf("falta %q en:\n%s", want, got)
		}
	}
	if strings.Contains(got, "Abiertos") || strings.Contains(got, "Entrar cambios ahora") || strings.Contains(got, "En la raíz no hay") {
		t.Errorf("sobra:\n%s", got)
	}
	// Si el proyecto no se deja leer, no hay ficha.
	if _, err := s.getProject(ctx, getProjectInput{Project: "a/otro"}); err == nil {
		t.Error("sin el proyecto contestó igual")
	}
}
