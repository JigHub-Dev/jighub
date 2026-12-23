package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/store"
)

// La lista dice el último cambio y lo que frena a cada agente, y puede dejar solo los que piden atención.
func TestAgentesPorLaManana(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{"robot", "tranquilo"} {
		expect(t, e.cpost(t, "/ajustes/agentes", url.Values{"handle": {h}, "nombre": {h}}), http.StatusSeeOther)
		expect(t, e.cpost(t, "/ajustes/agentes/"+h+"/tokens", url.Values{"nombre": {"CI"}, "dias": {"30"}, "permiso": {"project.read"}, "alcance": {"todos"}}), http.StatusOK)
	}
	expect(t, e.cpost(t, "/ajustes/agentes/robot/topes", url.Values{"por_hora": {"1"}}), http.StatusSeeOther)
	if err := e.q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: 1001, Parent: 1000, Kind: "land", Agent: "robot",
		Motive: "m", Task: "t", Folder: "f", Files: 1, LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	e.sql(t, `INSERT INTO change_authorship (project_id, tx, author_id, source) VALUES ($1, 1001, $2, 'token')`, p.ID, mustUser(t, e, "robot").ID)

	expect(t, e.get(t, "/ajustes/agentes"), http.StatusOK, "@1001 en equipo/jig", "frenado", "1 agente pide atención", "@tranquilo")
	body := expect(t, e.get(t, "/ajustes/agentes?ver=atencion"), http.StatusOK, "@robot")
	if strings.Contains(body, "@tranquilo") {
		t.Error("con ver=atencion sale un agente que no pide nada")
	}
}
