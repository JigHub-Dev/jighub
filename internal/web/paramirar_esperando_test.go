package web_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/store"
)

// «Se unirán solas» en «Para mirar» y la marca en /propuestas: salen a quien la dejó pedida (o responde por el agente que la
// pidió), solo mientras espera y solo de proyectos que hoy puede ver.

const esperando = "Se unirán solas"

func TestParaMirarEnseñaLasUnionesPedidasASuDueño(t *testing.T) {
	a := newAutoWeb(t)
	ctx := context.Background()
	a.propose("pia")
	page := func(handle, path string) string {
		a.as(handle)
		return expect(t, a.get(t, path), 200)
	}
	if strings.Contains(page("diego", "/para-mirar"), esperando) {
		t.Fatal("sale el apartado sin haber pedido nada")
	}
	if strings.Contains(page("eva", "/propuestas"), "Unir cuando pase</span>") {
		t.Fatal("marca en /propuestas sin nada pedido")
	}

	a.mustAsk("diego")
	b := page("diego", "/para-mirar")
	for _, want := range []string{esperando, `href="/equipo/jig/propuestas/1"`, "equipo/jig #1, versión 1", "Una guía"} {
		if !strings.Contains(b, want) {
			t.Fatalf("a quien la pidió le falta %q", want)
		}
	}
	// A nadie más, aunque pueda unir o sea quien la propuso.
	for _, who := range []string{"eva", "pia", "lia", "ext"} {
		if strings.Contains(page(who, "/para-mirar"), esperando) {
			t.Fatalf("%s ve lo que pidió otra persona", who)
		}
	}
	// Con un filtro de tipo la bandeja enseña avisos, no esto.
	if strings.Contains(page("diego", "/para-mirar?tipo=aprobacion"), esperando) {
		t.Fatal("sale con un filtro de tipo puesto")
	}
	if !strings.Contains(page("eva", "/propuestas"), "Unir cuando pase</span>") {
		t.Fatal("/propuestas no marca la que espera")
	}

	// La que pidió un agente sale a quien responde por él, con su nombre.
	diego := mustUser(t, a.env, "diego")
	bot, err := a.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "robot", DisplayName: "robot", ResponsibleUserID: &diego.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.pool(t).Exec(ctx, "UPDATE proposal_auto_merges SET requested_by = $1", bot.ID); err != nil {
		t.Fatal(err)
	}
	if b := page("diego", "/para-mirar"); !strings.Contains(b, "La dejó pedida @robot") {
		t.Fatal("quien responde por el agente no ve lo que dejó pedido")
	}
	if strings.Contains(page("eva", "/para-mirar"), esperando) {
		t.Fatal("eva ve lo que pidió el agente de diego")
	}

	// Sin acceso al proyecto no sale ni el título.
	if _, err := a.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: a.p.ID, Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.pool(t).Exec(ctx, "DELETE FROM org_members WHERE user_id = $1", diego.ID); err != nil {
		t.Fatal(err)
	}
	if b := page("diego", "/para-mirar"); strings.Contains(b, esperando) || strings.Contains(b, "equipo/jig #1, versión 1") {
		t.Fatal("se enseña una propuesta de un proyecto que ya no ve")
	}
}

func TestParaMirarQuitaLaUnionCuandoEntra(t *testing.T) {
	a := newAutoWeb(t)
	a.propose("pia")
	a.mustAsk("diego")
	a.green()
	a.run()
	a.as("diego")
	if b := expect(t, a.get(t, "/para-mirar"), 200); strings.Contains(b, esperando) {
		t.Fatal("sigue como pendiente después de unirse")
	}
}
