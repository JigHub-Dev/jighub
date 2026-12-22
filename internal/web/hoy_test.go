package web_test

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/store"
)

// «Hoy» cuenta lo de la persona y sus agentes en 24 horas, lo revertido, y nada de lo que no puede ver.
func TestHoyCuentaLoTuyoYSoloLoQuePuedesVer(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	ana := mustUser(t, e, "ana")
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, _ := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	robot, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "robot", DisplayName: "robot", ResponsibleUserID: &ana.ID})
	if err != nil {
		t.Fatal(err)
	}
	beto, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/hoy"), 200, "Nada que contar", "Recibirlo por correo")

	landAt(t, e, p, 10, "robot", "ana", "migrar", 48*time.Hour) // fuera de la ventana, pero se revierte hoy
	landAt(t, e, p, 11, "robot", "ana", "migrar", 2*time.Hour)
	landAt(t, e, p, 12, "beto", "", "ajeno", time.Hour)
	of := int64(10)
	if err := e.q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: 13, Parent: 12, Kind: "revert", OfTx: &of, Agent: "jigd", Motive: "revierte", Folder: "f",
		LandedAt: pgtype.Timestamptz{Time: time.Now().Add(-time.Minute), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	b := expect(t, e.get(t, "/hoy"), 200, "Lo que entró: 1 cambio", "Revertido", "@10 revertido en @13", "equipo/jig")
	if strings.Contains(b, "/u/beto") {
		t.Errorf("lo de otra persona no es tuyo: %.900s", b)
	}

	// El correo está apagado: la pasada no deja nada hasta que se enciende.
	noon := time.Date(time.Now().UTC().Year(), time.Now().UTC().Month(), time.Now().UTC().Day(), 13, 0, 0, 0, time.UTC)
	if n, err := e.srv.DayDigestsForTest(ctx, noon); err != nil || n != 0 {
		t.Fatalf("apagado: %d %v", n, err)
	}
	expect(t, e.cpost(t, "/hoy/correo", url.Values{"correo": {"si"}}), 303)
	if n, err := e.srv.DayDigestsForTest(ctx, noon.Add(-6*time.Hour)); err != nil || n != 0 {
		t.Fatalf("antes de las 12 UTC: %d %v", n, err)
	}
	if n, err := e.srv.DayDigestsForTest(ctx, noon); err != nil || n != 1 {
		t.Fatalf("encendido: %d %v", n, err)
	}
	if n, err := e.srv.DayDigestsForTest(ctx, noon.Add(time.Hour)); err != nil || n != 0 {
		t.Fatalf("una vez al día: %d %v", n, err)
	}
	if n, _ := e.q.CountOpenNotifications(ctx, ana.ID); n != 0 {
		t.Errorf("el resumen del día no engorda el contador: %d", n)
	}
	expect(t, e.get(t, "/para-mirar"), 200, "Hoy: ", "Ver Hoy")

	// beto no es de la organización: ni los cambios ni los avisos de un proyecto privado.
	e.sessionFor(t, beto.ID)
	b = expect(t, e.get(t, "/hoy"), 200, "Nada que contar")
	// La cabecera de todas las páginas lleva <meta name="robots">, que no es el agente.
	if sin := strings.ReplaceAll(b, `name="robots"`, ""); strings.Contains(sin, "equipo/jig") || strings.Contains(sin, "robot") {
		t.Errorf("privado para beto: %.900s", b)
	}
	_ = robot
}
