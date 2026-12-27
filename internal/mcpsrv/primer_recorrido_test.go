package mcpsrv

// El primer recorrido de un agente que no conoce jighub: cada respuesta dice qué hacer después.

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/authz"
	"jighub/internal/tokens"
)

// recorrido es /mcp con un agente dentro y una API de mentira que contesta lo de answers, por «MÉTODO ruta».
func recorrido(t *testing.T, answers map[string]string, asked *[]string) func(string, map[string]any) (string, bool) {
	t.Helper()
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if asked != nil {
			*asked = append(*asked, r.Method+" "+r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		body, ok := answers[r.Method+" "+r.URL.Path]
		if status, rest, failed := strings.Cut(body, " "); failed && (status == "403" || status == "422") {
			code, _ := strconv.Atoi(status)
			w.WriteHeader(code)
			body = rest
		}
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			body = `{"error":{"code":"not_found","message":"No está."}}`
		}
		_, _ = io.WriteString(w, body)
	})
	ts := httptest.NewServer(New(Deps{
		Authenticate: func(context.Context, string, string) (tokens.Principal, error) {
			return tokens.Principal{Actor: authz.Actor{Kind: "agent", Handle: "robot"}}, nil
		},
		Allow:    func(context.Context, tokens.Principal) (time.Duration, string, bool) { return 0, "", true },
		API:      api,
		Internal: func(ctx context.Context, _ tokens.Principal, _ string) context.Context { return ctx },
		Version:  "test",
	}))
	t.Cleanup(ts.Close)
	cs := filteredClient(t, ts, "")
	return func(name string, args map[string]any) (string, bool) {
		t.Helper()
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return res.Content[0].(*mcp.TextContent).Text, res.IsError
	}
}

func says(t *testing.T, got string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("falta %q en:\n%s", w, got)
		}
	}
}

func TestUnArgumentoMalPuestoDiceQueSeAdmite(t *testing.T) {
	var asked []string
	call := recorrido(t, nil, &asked)
	for _, c := range []struct {
		tool string
		args map[string]any
		want []string
	}{
		{"comment", map[string]any{"project": "a/b", "number": 1, "body": "x"},
			[]string{"Argumentos de comment no válidos", "«number» no existe", "¿«issue»", "obligatorio project, body", "proposal (un número entero)"}},
		{"get_issue", map[string]any{"project": "a/b"}, []string{"falta «number»", "obligatorio project, number (un número entero)"}},
		{"get_issue", map[string]any{"project": "a/b", "number": "1"}, []string{"«number» tiene que ser un número entero y llegó un texto"}},
		{"take_issue", map[string]any{"can": "go"}, []string{"«can» tiene que ser una lista y llegó un texto"}},
		{"write_files", map[string]any{"project": "a/b", "motive": "x", "edits": []any{}}, []string{"«edits» no existe (va dentro de cada elemento de «files»)"}},
		{"propose_change", map[string]any{"project": "a/b", "files": []any{map[string]any{"file": "a"}}}, []string{"(en «files[]»)", "Acepta cada elemento de files: obligatorio path"}},
	} {
		got, failed := call(c.tool, c.args)
		if !failed || strings.Contains(got, "validating") {
			t.Errorf("%s %v: %s", c.tool, c.args, got)
		}
		says(t, got, c.want...)
	}
	if len(asked) != 0 {
		t.Errorf("un argumento mal puesto no llega a la API: %v", asked)
	}
}

const takenIssue = `{"taken":true,"number":4,"agent":"robot","expires_at":"2030-01-01T00:00:00Z","holding":1,"limit":3,"brief":"jig land \"qué hiciste, fixes #4\""}`

func TestElEncargoNoMandaEntrarAQuienNoPuede(t *testing.T) {
	for can, lands := range map[string]bool{`["project.read","project.comment","project.propose"]`: false, `["project.read","project.land"]`: true} {
		call := recorrido(t, map[string]string{
			"POST /api/v1/projects/a/b/queue/next": takenIssue,
			"GET /api/v1/projects/a/b":             `{"can":` + can + `}`,
		}, nil)
		got, failed := call("take_issue", map[string]any{"project": "a/b"})
		if failed {
			t.Fatal(got)
		}
		if lands {
			says(t, got, "para entrar", "report_check")
		} else {
			says(t, got, "Aquí no puedes entrar cambios", "no lo sueltes", "ask_question (issue=4")
			if strings.Contains(got, "report_check") {
				t.Errorf("sin permiso no se le manda a report_check:\n%s", got)
			}
		}
	}
}

func TestLaColaYElAtascoDicenElPasoSiguiente(t *testing.T) {
	var asked []string
	call := recorrido(t, map[string]string{
		"POST /api/v1/projects/a/b/queue/next":             `{"taken":false}`,
		"POST /api/v1/projects/a/b/issues/2/queue/renew":   `{"number":2,"expires_at":"2030-01-01T00:00:00Z"}`,
		"PUT /api/v1/projects/a/b/issues/2/claim":          `403 {"error":{"code":"claims_off","message":"Este proyecto no deja apartar tareas."}}`,
		"GET /api/v1/projects/a/b/land-status":             `{"can_land":false,"reasons":[{"reason":"Sin permiso."}]}`,
		"POST /api/v1/projects/a/b/issues/2/queue/release": `422 {"error":{"code":"invalid","message":"di en pocas palabras por qué lo sueltas"}}`,
	}, &asked)
	got, _ := call("take_issue", map[string]any{"project": "a/b"})
	says(t, got, "get_issue", "list_issues", "ask_question")
	got, _ = call("queue_update", map[string]any{"project": "a/b", "number": 2, "action": "renew", "stuck": true})
	says(t, got, "atascado", "ask_question (issue=2", "sin stuck")
	got, _ = call("claim_task", map[string]any{"project": "a/b", "number": 2})
	says(t, got, "no deja apartar", "take_issue", "comment")
	got, _ = call("can_land", map[string]any{"project": "a/b"})
	says(t, got, "propose_change", "for=turn")
	got, _ = call("queue_update", map[string]any{"project": "a/b", "number": 2, "action": "stuck"})
	says(t, got, "renew con stuck=true")
	got, _ = call("get_answer", map[string]any{"project": "a/b", "id": "1"})
	says(t, got, "list_questions")

	got, _ = call("queue_update", map[string]any{"project": "a/b", "number": 2, "action": "release"})
	says(t, got, "por qué lo sueltas", "«reason»", "«tried»")

	before := len(asked)
	got, _ = call("queue_update", map[string]any{"project": "a/b", "number": 2, "action": "add"})
	says(t, got, "solo lo hace una persona", "ask_question (project=a/b, issue=2)")
	if len(asked) != before {
		t.Errorf("no había nada que pedir a la API: %v", asked[before:])
	}
}

func TestLaFichaDelProyectoSegunLoQuePuedes(t *testing.T) {
	for _, c := range []struct {
		can        string
		want, lack []string
	}{
		{`["project.read","project.comment","project.propose"]`, []string{"queda como propuesta", "take_issue", "ask_question (blocked=true)"}, []string{"jig land"}},
		{`["project.read"]`, []string{"este token no deja preguntar"}, []string{"jig land", "take_issue", "ask_question (blocked"}},
		{`["project.read","project.comment","project.land"]`, []string{"jig land"}, []string{"queda como propuesta"}},
	} {
		call := recorrido(t, map[string]string{
			"GET /api/v1/projects/a/b":             `{"org":"a","slug":"b","role":"contributor","can":` + c.can + `}`,
			"GET /api/v1/projects/a/b/first-steps": `{"where":"remote","steps":[{"command":"jig land \"por qué\""}]}`,
		}, nil)
		got, failed := call("get_project", map[string]any{"project": "a/b"})
		if failed {
			t.Fatal(got)
		}
		says(t, got, c.want...)
		for _, x := range c.lack {
			if strings.Contains(got, x) {
				t.Errorf("con %s sobra %q:\n%s", c.can, x, got)
			}
		}
	}
}
