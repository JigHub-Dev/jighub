package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
)

// La bandeja se filtra por tipo, proyecto y guardados, y «todo hecho» respeta el tipo; `jh` manda los mismos filtros.
func TestAPIFiltrarAvisos(t *testing.T) {
	f := setup(t)
	f.a.SetTools(api.Tools{})
	ctx := context.Background()
	for _, n := range []struct {
		kind, title string
		saved       bool
		project     bool
	}{{"mention", "te mencionan", false, true}, {"review_request", "revisa esto", false, false}, {"assigned", "te asignan", true, false}} {
		var project any
		if n.project {
			project = f.pub.ID
		}
		if _, err := f.pool.Exec(ctx, `INSERT INTO notifications (user_id, project_id, kind, urgency, subject, title, saved_at)
			VALUES ($1, $2, $3, 'resumen', $4, $4, CASE WHEN $5 THEN now() END)`, f.ana.ID, project, n.kind, n.title, n.saved); err != nil {
			t.Fatal(err)
		}
	}
	mine := f.token(t, f.ana, f.ana, authz.UserRead, authz.UserNotifications)
	for query, want := range map[string]string{"?type=mencion": "te mencionan", "?project=ACME/abierto": "te mencionan", "?saved=true": "te asignan", "?type=revision": "revisa esto"} {
		code, _, list := f.send("GET", "/api/v1/user/notifications"+query, mine, "")
		if code != http.StatusOK || len(list) != 1 || list[0].(map[string]any)["title"] != want {
			t.Errorf("%s: %d %v", query, code, list)
		}
	}
	for _, query := range []string{"?type=nada", "?project=sinbarra"} {
		if code, obj, _ := f.send("GET", "/api/v1/user/notifications"+query, mine, ""); code != http.StatusUnprocessableEntity {
			t.Errorf("%s: %d %v", query, code, obj)
		}
	}
	if code, obj, _ := f.send("POST", "/api/v1/user/notifications/done-all", mine, `{"type":"mencion"}`); code != http.StatusOK || obj["done"] != float64(1) {
		t.Fatalf("todo hecho de un tipo: %d %v", code, obj)
	}
	jh := jhDe(t, f.servidor(t), mine)
	if code, out := jh("avisos", "--tipo", "revision"); code != 0 || !strings.Contains(out, "revisa esto") || strings.Contains(out, "te asignan") {
		t.Errorf("jh avisos --tipo: %d %s", code, out)
	}
	if code, out := jh("avisos", "--guardados"); code != 0 || !strings.Contains(out, "te asignan") || strings.Contains(out, "revisa esto") {
		t.Errorf("jh avisos --guardados: %d %s", code, out)
	}
	// No leídos: lo marcado como visto deja de salir.
	if _, err := f.pool.Exec(ctx, `UPDATE notifications SET state = 'vista' WHERE title = 'revisa esto'`); err != nil {
		t.Fatal(err)
	}
	if code, out := jh("avisos", "--no-leidos"); code != 0 || !strings.Contains(out, "te asignan") || strings.Contains(out, "revisa esto") {
		t.Errorf("jh avisos --no-leidos: %d %s", code, out)
	}
}
