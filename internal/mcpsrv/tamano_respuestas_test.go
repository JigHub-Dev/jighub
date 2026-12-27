package mcpsrv

// Lo que un agente recibe en cada llamada frecuente le gasta contexto: con un proyecto de 30 issues, con comentarios y
// eventos, cada respuesta tiene un tope de bytes.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/tokens"
)

func sizedSession(t *testing.T) (context.Context, *session) {
	t.Helper()
	ctx := context.Background()
	const base = "https://jighub.example/acme/tienda"
	uid := func(n int) string { return fmt.Sprintf("0190a1b2-7c3d-7000-8000-%012d", n) }
	who := func(handle, kind string) map[string]any { return map[string]any{"handle": handle, "kind": kind} }
	title := func(n int) string {
		return fmt.Sprintf("El carrito pierde los artículos al cambiar de moneda (caso %d)", n)
	}
	motive := "Guardar el carrito en el servidor antes de recalcular los precios, para que no se pierda al cambiar de moneda"
	said := "Lo reproduje con dos pestañas abiertas: la segunda pisa el carrito de la primera. Propongo guardar la versión del carrito y rechazar la escritura vieja; ¿os vale así antes de que siga?"

	var list, thread, userEvents, projectEvents, changes []any
	for n := 1; n <= 30; n++ {
		list = append(list, map[string]any{"number": n, "title": title(n), "kind": "bug", "state": "open", "org": "acme", "project": "tienda",
			"assignees": []any{who("claude-1", "agent")}, "labels": []any{map[string]any{"name": "carrito"}}, "milestone": "v1.4"})
		userEvents = append(userEvents, map[string]any{"id": strconv.Itoa(4000 + n), "kind": "mention", "state": "nueva", "title": "@marta te mencionó en " + title(n),
			"body": said[:120], "project": "acme/tienda", "count": 1, "updated_at": "2026-12-27T03:04:05Z",
			"url": fmt.Sprintf("%s/issues/%d#c-%s", base, n, uid(n))})
		projectEvents = append(projectEvents, map[string]any{"id": 9000 + n, "type": "issue.opened", "actor": "marta", "title": title(n),
			"created_at": "2026-12-27T03:04:05Z", "data": map[string]any{"number": n, "url": fmt.Sprintf("%s/issues/%d", base, n)}})
		changes = append(changes, map[string]any{"tx": 500 - n, "kind": "land", "agent": "claude-1", "human": "marta", "motive": motive,
			"created_at": "2026-12-27T03:04:05Z"})
	}
	for n := 1; n <= 10; n++ {
		thread = append(thread, map[string]any{"id": uid(n), "author": who("claude-1", "agent"), "body": said, "created_at": "2026-12-27T03:04:05Z", "reply": n%3 == 0})
	}
	ref := func(n int) map[string]any { return map[string]any{"number": n, "title": title(n), "state": "open"} }
	sheet := map[string]any{"number": 7, "title": title(7), "kind": "bug", "state": "open", "author": who("marta", "person"), "url": base + "/issues/7",
		"assignees": []any{who("claude-1", "agent")}, "labels": []any{map[string]any{"name": "carrito"}}, "milestone": "v1.4",
		"body": strings.Repeat(said+"\n\n", 3), "thread": thread, "comments": 10, "blocked_by": []any{ref(3), ref(4)},
		"lands": []any{map[string]any{"tx": 480, "rel": "refs", "state": "landed", "motive": motive}, map[string]any{"tx": 482, "rel": "refs", "state": "landed", "motive": motive}}}
	item := func(n int) map[string]any {
		return map[string]any{"project": "acme/tienda", "number": n, "title": title(n)}
	}
	with := func(m map[string]any, kv ...any) map[string]any {
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	var feedback, notes []any
	for n := 1; n <= 4; n++ {
		feedback = append(feedback, map[string]any{"project": "acme/tienda", "tx": 470 + n, "id": uid(n), "kind": "reparo", "by": "marta", "path": "internal/carrito/guardar.go",
			"line": 40 + n, "text": said[:100], "motive": motive})
		notes = append(notes, map[string]any{"project": "acme/tienda", "path": "internal/carrito/", "text": said, "agent": "claude-2", "by": "marta", "created_at": "2026-12-27T03:04:05Z"})
	}
	resume := map[string]any{"agent": "claude-1",
		"queue":    []any{with(item(7), "expires_at", "2026-12-27T13:04:05Z")},
		"assigned": []any{item(8), item(9), item(10), item(11)},
		"plans":    []any{with(item(2), "total", 5, "done", 2, "in_progress", 1, "pending", 2)},
		"lost":     []any{with(item(12), "outcome", "caducado", "at", "2026-12-26T13:04:05Z")},
		"reverted": []any{map[string]any{"project": "acme/tienda", "tx": 491, "of_tx": 480, "motive": motive, "why": "la prueba del carrito quedó en rojo"}},
		"feedback": feedback, "notes": notes,
		"folders": []any{map[string]any{"project": "acme/tienda", "folder": "tienda-03", "task": "carrito por moneda", "files": 4, "paths": []any{"internal/carrito/guardar.go"}}},
	}
	brief := issues.Brief(ctx, "claude-1", "acme.tienda", base+"/issues/7", issues.Issue{Number: 7, Title: title(7)}, strings.Repeat(said+"\n\n", 3), jigd.PruebasSolas)
	answers := map[string]any{
		"GET /api/v1/user/resume": resume,
		"GET /api/v1/proposals":   map[string]any{"data": []any{with(item(3), "org", "acme", "project", "tienda"), with(item(4), "org", "acme", "project", "tienda")}},
		"GET /api/v1/projects/acme/tienda": map[string]any{"org": "acme", "slug": "tienda", "name": "Tienda", "description": "La tienda en línea de Acme: catálogo, carrito y pagos.",
			"visibility": "private", "jig_project": "acme.tienda", "url": base, "role": "developer",
			"can": []any{"project.read", "project.comment", "project.propose", "project.land"}, "sections": map[string]any{"issues": true, "wiki": true}},
		"GET /api/v1/projects/acme/tienda/trunk":       map[string]any{"tip": 500, "green": 498, "status": "unverified", "unverified": 2, "agents_working": 3},
		"GET /api/v1/projects/acme/tienda/land-status": map[string]any{"can_land": true},
		"GET /api/v1/projects/acme/tienda/tree": map[string]any{"entries": []any{map[string]any{"path": "README.md", "kind": "file"},
			map[string]any{"path": "cmd", "kind": "dir"}, map[string]any{"path": "internal", "kind": "dir"}, map[string]any{"path": "go.mod", "kind": "file"}}},
		"GET /api/v1/projects/acme/tienda/issues":      map[string]any{"data": list},
		"GET /api/v1/projects/acme/tienda/issues/7":    sheet,
		"POST /api/v1/projects/acme/tienda/queue/next": map[string]any{"taken": true, "number": 7, "agent": "claude-1", "expires_at": "2026-12-27T13:04:05Z", "holding": 1, "limit": 3, "brief": brief.Text},
		"GET /api/v1/user/events":                      map[string]any{"data": userEvents, "next_cursor": "eyJhIjoxNzk4MzQ3ODQ1LCJrIjoibjQwMzAifQ"},
		"GET /api/v1/projects/acme/tienda/events":      map[string]any{"data": projectEvents, "next_cursor": "OTAzMA"},
		"GET /api/v1/projects/acme/tienda/changes":     map[string]any{"data": changes},
	}
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if v, ok := answers[r.Method+" "+r.URL.Path]; ok {
			_ = json.NewEncoder(w).Encode(v)
			return
		}
		_, _ = io.WriteString(w, `{}`)
	})
	s := &session{d: Deps{API: api, Internal: func(ctx context.Context, _ tokens.Principal, _ string) context.Context { return ctx }}, req: ctx}
	s.c.pr.Actor.Kind = "agent"
	return ctx, s
}

func TestTamanoDeLasRespuestasFrecuentes(t *testing.T) {
	ctx, s := sizedSession(t)
	const p = "acme/tienda"
	issue := getIssueInput{issueRef: issueRef{Project: p, Number: 7}}
	for _, c := range []struct {
		name  string
		limit int
		call  func() (string, error)
		keeps []string
	}{
		{"my_status", 5_600, func() (string, error) { return s.myStatus(ctx, myStatusInput{Agent: "claude-1"}) },
			[]string{"acme/tienda#7", "caso 12", "@491", "guardar.go:41", "tienda-03", "claude-2"}},
		{"get_project", 1_600, func() (string, error) { return s.getProject(ctx, getProjectInput{Project: p}) }, []string{"acme.tienda", "README.md"}},
		{"list_issues", 4_900, func() (string, error) { return s.listIssues(ctx, listIssuesInput{Project: p}) }, []string{"#30", "v1.4"}},
		{"get_issue", 4_550, func() (string, error) { return s.getIssue(ctx, issue) },
			[]string{"Lo bloquea #4 (abierto)", "@482 (refs", "0190a1b2-7c3d-7000-8000-000000000010", "caso 7"}},
		{"take_issue", 2_450, func() (string, error) { return s.takeIssue(ctx, takeIssueInput{Project: p}) }, []string{"jig start", "action=release"}},
		{"list_events", 11_500, func() (string, error) { return s.listEvents(ctx, eventListInput{}) },
			[]string{"[4030]", `get_issue project="acme/tienda" number=30`, "0190a1b2-7c3d-7000-8000-000000000030", "cursor=eyJ"}},
		{"list_events de proyecto", 5_850, func() (string, error) { return s.listEvents(ctx, eventListInput{Project: p}) },
			[]string{"[9030]", "#30", "cursor=OTAzMA"}},
		{"list_changes", 4_850, func() (string, error) { return s.listChanges(ctx, listChangesInput{Project: p}) }, []string{"@470", "marta"}},
	} {
		out, err := c.call()
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		t.Logf("%s: %d bytes", c.name, len(out))
		if len(out) > c.limit {
			t.Errorf("%s: %d bytes, el tope es %d", c.name, len(out), c.limit)
		}
		for _, w := range c.keeps {
			if !strings.Contains(out, w) {
				t.Errorf("%s: falta %q en:\n%s", c.name, w, out)
			}
		}
		if testing.Verbose() {
			t.Log(out)
		}
	}
}
