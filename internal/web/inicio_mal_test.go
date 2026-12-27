package web_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/store"
)

// «Lo que salió mal» solo lee lo de cada proyecto si una consulta previa dice que lo hay: si esa consulta se deja algo, un
// intento o un despliegue fallido desaparecen de Inicio y dice «Va bien».
func TestInicioEnsenaLoQueSalioMal(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	expect(t, e.get(t, "/?trozo=arriba"), http.StatusOK)
	for _, f := range [][2]any{
		{"/equipo/jig/issues", url.Values{"titulo": {"Arreglar la barra"}, "texto": {"cuerpo"}}},
		{"/equipo/jig/ajustes/entornos", url.Values{"nombre": {"produccion"}, "quien": {"elegidas"}, "personas": {"ana"}, "nuevo": {"1"}}},
		{"/equipo/jig/entornos/produccion/desplegar", url.Values{"cambio": {"1"}}},
	} {
		if w := e.cpost(t, f[0].(string), f[1].(url.Values)); w.Code != http.StatusSeeOther {
			t.Fatalf("%s: %d", f[0], w.Code)
		}
	}
	var deploy, project, issue uuid.UUID
	if err := e.pool(t).QueryRow(ctx, "SELECT d.id, d.project_id, i.id FROM deployments d JOIN issues i ON i.project_id = d.project_id").Scan(&deploy, &project, &issue); err != nil {
		t.Fatal(err)
	}
	if w := e.cpost(t, "/equipo/jig/despliegues/"+deploy.String()+"/estado", url.Values{"estado": {"fallido"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("marcar el despliegue: %d", w.Code)
	}
	if err := e.q.QueueAttemptAdd(ctx, store.QueueAttemptAddParams{ProjectID: project, IssueID: issue, Agent: "agente-1", Outcome: "soltado",
		EndedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/?trozo=arriba"), http.StatusOK, "Falló un despliegue", "Falló el intento de un agente: Arreglar la barra")
}
