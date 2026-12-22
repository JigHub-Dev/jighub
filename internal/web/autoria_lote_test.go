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

// landsSueltos deja en el índice de equipo/jig un @N de cada nombre, por encima de los del jigd falso.
func landsSueltos(t *testing.T, e *env, agents ...string) {
	t.Helper()
	ctx := context.Background()
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: mustOrg(t, e).ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	for i, a := range agents {
		tx := int64(1000 + i)
		if err := e.q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: tx, Parent: tx - 1, Kind: "land", Agent: a, Motive: "m",
			LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAutoriaEnLoteDesdeLaWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t) // ana, dueña
	ana := mustUser(t, e, "ana")
	org := mustOrg(t, e).ID.String()
	landsSueltos(t, e, "lote-a", "lote-b", "lote-c")

	b := expect(t, e.get(t, "/ajustes/autoria"), 200, `value="lote-a"`, `value="lote-b"`, "Marcar todos", `action="/ajustes/autoria/nombres/lote"`)
	if strings.Contains(b, `value="lote-a" checked`) {
		t.Fatal("nada llega marcado si no se pide")
	}
	b = expect(t, e.get(t, "/ajustes/autoria?marcar=sueltos&org=equipo"), 200, "Quitar las marcas")
	if !strings.Contains(b, `value="lote-a" checked`) || !strings.Contains(b, `value="lote-c" checked`) {
		t.Fatal("«Marcar todos» trae la lista marcada")
	}

	// Un nombre que no está en la lista rechaza el lote entero.
	w := e.cpost(t, "/ajustes/autoria/nombres/lote", url.Values{"organizacion": {org}, "cuenta": {ana.ID.String()}, "nombre": {"lote-a", "git"}})
	expect(t, w, 303)
	expect(t, e.follow(t, w, "/ajustes/autoria"), 200, "No se vinculó nada", `value="lote-a"`)

	w = e.cpost(t, "/ajustes/autoria/nombres/lote", url.Values{"organizacion": {org}, "cuenta": {ana.ID.String()}, "nombre": {"lote-a", "lote-b"}})
	expect(t, w, 303)
	expect(t, e.follow(t, w, "/ajustes/autoria"), 200, "2 nombres vinculados", "Quitar marcados")

	w = e.cpost(t, "/ajustes/autoria/nombres/quitar", url.Values{"organizacion": {org}, "nombre": {"lote-a", "lote-b"}})
	expect(t, w, 303)
	expect(t, e.follow(t, w, "/ajustes/autoria"), 200, "2 vínculos quitados", "No hay ningún nombre vinculado")

	// Quien no administra no ve los nombres ni puede mandarlos.
	e.addUser(t, "beto", "contributor", false)
	e.cookie = e.loginAs(t, "beto")
	b = expect(t, e.get(t, "/ajustes/autoria?marcar=sueltos&org=equipo"), 200, "Los vincula quien administra la organización")
	if strings.Contains(b, "lote-a") {
		t.Fatal("los nombres de los troncos solo los ve quien administra")
	}
	w = e.cpost(t, "/ajustes/autoria/nombres/lote", url.Values{"organizacion": {org}, "cuenta": {mustUser(t, e, "beto").ID.String()}, "nombre": {"lote-a"}})
	expect(t, w, 303)
	expect(t, e.follow(t, w, "/ajustes/autoria"), 200, "Solo quien administra")
}
