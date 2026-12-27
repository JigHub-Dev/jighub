package api_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/review"
	"jighub/internal/store"
)

// Un issue repartido se lee y se da por visto como pedido; darlo por visto es de una persona y aprueba solo lo que las revisiones
// le dejan aprobar.
func TestPedidoDeUnIssueDarPorVisto(t *testing.T) {
	f := setup(t)
	ana, bot, base := pedidoAPI(t, f)
	if code, obj, _ := f.send("POST", base+"/issues", ana, `{"title":"Que se pueda exportar"}`); code != 201 {
		t.Fatalf("el issue: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base+"/issues/1/plan", bot, `{"tasks":[{"id":"a","title":"El archivo"},{"id":"b","title":"El botón"}]}`); code != 201 {
		t.Fatalf("un agente reparte lo pedido: %d %v", code, obj)
	}

	// @1, de un agente ajeno; @2, del agente de ana: de ese no hay visto bueno suyo.
	for tx, agent := range map[int64]string{1: "de-otra-persona", 2: "claude-ana"} {
		if err := f.q.UpsertTrunkRecord(t.Context(), store.UpsertTrunkRecordParams{ProjectID: f.pub.ID, Tx: tx, Parent: tx - 1, Kind: "land", Agent: agent, Motive: "parte",
			Files: 1, LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
			t.Fatal(err)
		}
		if _, err := f.pool.Exec(t.Context(), "INSERT INTO issue_land_links (project_id, issue_project_id, issue_number, tx, rel) VALUES ($1, $1, 2, $2, 'fixes')", f.pub.ID, tx); err != nil {
			t.Fatal(err)
		}
	}
	read := func(token string) (out struct {
		Member  bool             `json:"member"`
		Unseen  int              `json:"changes_unseen"`
		Spend   *json.RawMessage `json:"spend"`
		Counts  struct{ Total int }
		Changes []struct {
			Tx   uint64 `json:"tx"`
			Seen bool   `json:"seen"`
		} `json:"changes"`
	}) {
		code, obj, _ := f.send("GET", base+"/requests/1", token, "")
		if code != 200 {
			t.Fatalf("leer: %d %v", code, obj)
		}
		raw, _ := json.Marshal(obj)
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got := read(ana); !got.Member || got.Spend == nil || got.Counts.Total != 2 || len(got.Changes) != 2 || got.Unseen != 2 {
		t.Fatalf("antes: %+v", got)
	}
	if got := read(""); got.Member || got.Spend != nil {
		t.Fatalf("sin sesión ve lo de miembros: %+v", got)
	}

	if code, obj, _ := f.send("POST", base+"/requests/1/seen", bot, ""); code != 403 {
		t.Fatalf("un agente da por visto: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base+"/requests/1/seen", ana, `{"changes":[{"tx":9}]}`); code != 422 {
		t.Fatalf("un @N que no es del pedido: %d %v", code, obj)
	}
	code, obj, _ := f.send("POST", base+"/requests/1/seen", ana, "")
	raw, _ := json.Marshal(obj["not_approved"])
	if code != 200 || obj["seen"] != float64(2) || obj["approved"] != float64(1) || obj["changes_unseen"] != float64(0) || string(raw) != `[{"reason":"own","tx":2}]` {
		t.Fatalf("dar por visto: %d %v", code, obj)
	}
	var approved []int64
	if err := f.pool.QueryRow(t.Context(), "SELECT array_agg(tx ORDER BY tx) FROM land_reviews WHERE project_id = $1 AND state = 'ok'", f.pub.ID).Scan(&approved); err != nil || len(approved) != 1 || approved[0] != 1 {
		t.Fatalf("vistos buenos: %v %v", approved, err)
	}
	if got := read(ana); got.Unseen != 0 || !got.Changes[0].Seen {
		t.Fatalf("después: %+v", got)
	}
}

func pedidoAPI(t *testing.T, f *fixture) (ana, bot, base string) {
	t.Helper()
	cs := conv.New(f.pool, f.q)
	l := labels.New(f.q, cs)
	f.a.SetIssues(api.IssueTools{Issues: issues.New(f.pool, f.q, cs, l), Conv: cs, Labels: l})
	f.a.SetTools(api.Tools{Conv: cs, Reviews: review.New(f.q, cs)})
	for _, u := range []store.User{f.ana, f.bot} {
		if err := f.q.SetProjectUserRole(t.Context(), store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &u.ID, Role: "maintainer"}); err != nil {
			t.Fatal(err)
		}
	}
	perms := []authz.Action{authz.ProjectRead, authz.ProjectComment, authz.ProjectLand}
	return f.token(t, f.ana, f.ana, perms...), f.token(t, f.bot, f.ana, perms...), "/api/v1/projects/acme/abierto"
}

// Sin issue ni nada creado: lo que entra desde una conversación y sus subagentes es un pedido; dar por visto es de una persona
// y lo que entra después queda por ver.
func TestPedidoAutomaticoDarPorVisto(t *testing.T) {
	f := setup(t)
	ana, bot, base := pedidoAPI(t, f)
	land := func(tx int64, agent, task string) {
		t.Helper()
		if err := f.q.UpsertTrunkRecord(t.Context(), store.UpsertTrunkRecordParams{ProjectID: f.pub.ID, Tx: tx, Parent: tx - 1, Kind: "land", Agent: agent, Task: task, Motive: "parte",
			Files: 1, LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
			t.Fatal(err)
		}
	}
	land(1, "claude-a1b2c3", "Que se pueda exportar")
	land(2, "otra-persona", "Otra cosa")
	land(3, "claude-a1b2c3/general-9f9f9f", "El botón")
	type group struct {
		Change  uint64 `json:"change"`
		Title   string `json:"title"`
		Total   int    `json:"changes_total"`
		Unseen  int    `json:"changes_unseen"`
		Changes []struct{ Tx uint64 }
	}
	read := func(token string) []group {
		t.Helper()
		code, obj, _ := f.send("GET", base+"/auto-requests", token, "")
		if code != 200 {
			t.Fatalf("leer: %d %v", code, obj)
		}
		var out struct{ Requests []group }
		raw, _ := json.Marshal(obj)
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		return out.Requests
	}
	got := read("")
	if len(got) != 2 || got[0].Change != 1 || got[0].Title != "Que se pueda exportar" || got[0].Total != 2 || got[0].Unseen != 2 || got[1].Change != 2 {
		t.Fatalf("agrupados: %+v", got)
	}
	if code, obj, _ := f.send("POST", base+"/auto-requests/1/seen", bot, ""); code != 403 {
		t.Fatalf("un agente da por visto: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base+"/auto-requests/99/seen", ana, ""); code != 404 {
		t.Fatalf("un @N de ningún pedido: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base+"/auto-requests/3/seen", ana, ""); code != 200 || obj["seen"] != float64(2) || obj["changes_unseen"] != float64(0) {
		t.Fatalf("dar por visto: %d %v", code, obj)
	}
	land(4, "claude-a1b2c3", "Un retoque")
	got = read(ana)
	if got[0].Change != 1 || got[0].Total != 3 || got[0].Unseen != 1 || got[1].Unseen != 1 {
		t.Fatalf("después: %+v", got)
	}
}
