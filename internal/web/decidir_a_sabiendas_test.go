package web_test

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// apagadoElPrimero comprueba que ese formulario solo se envía pulsando un botón: su primer botón de envío está apagado.
func apagadoElPrimero(t *testing.T, page, action string) {
	t.Helper()
	form := regexp.MustCompile(`(?s)<form[^>]*action="[^"]*` + action + `[^"]*"[^>]*>.*?</form>`).FindString(page)
	if form == "" {
		t.Fatalf("no está el formulario de %s", action)
	}
	if first := regexp.MustCompile(`<button[^>]*>`).FindString(form); !strings.Contains(first, " disabled") {
		t.Errorf("%s: el primer botón es %q", action, first)
	}
}

func TestElMotivoSeMandaConSuBoton(t *testing.T) {
	e := newVivoEnv(t)
	e.login(t)
	apagadoElPrimero(t, expect(t, e.get(t, "/equipo/jig/aprobaciones"), http.StatusOK), "/aprobaciones/A3/rechazar")
}

// Un despliegue que retira algo más nuevo se aprueba donde se ve qué retira: Inicio lleva allí. El que no retira nada se sigue
// aprobando en la fila.
func TestInicioLlevaAVerLoQueSeRetira(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ana := e.cookie
	ctx := context.Background()
	const base = "/equipo/jig"
	post := func(path string, form url.Values) {
		t.Helper()
		if w := e.cpost(t, base+path, form); w.Code != http.StatusSeeOther {
			t.Fatalf("%s: %d", path, w.Code)
		}
	}
	id := func(env string, tx int) string {
		t.Helper()
		var out uuid.UUID
		if err := e.pool(t).QueryRow(ctx, "SELECT d.id FROM deployments d JOIN environments e ON e.id = d.environment_id WHERE e.name = $1 AND d.tx = $2", env, tx).Scan(&out); err != nil {
			t.Fatal(env, tx, err)
		}
		return out.String()
	}
	for _, env := range []string{"produccion", "pruebas"} {
		post("/ajustes/entornos", url.Values{"nombre": {env}, "quien": {"entran"}, "nuevo": {"1"}})
	}
	post("/entornos/produccion/desplegar", url.Values{"cambio": {"3"}})
	post("/despliegues/"+id("produccion", 3)+"/estado", url.Values{"estado": {"correcto"}})
	if _, err := e.pool(t).Exec(ctx, "UPDATE environments SET needs_approval = true"); err != nil {
		t.Fatal(err)
	}
	// Lo pide otra persona: nadie aprueba lo suyo.
	bea, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "bea", DisplayName: "Bea"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, addMember(mustOrg(t, e).ID, bea.ID, "owner")); err != nil {
		t.Fatal(err)
	}
	e.cookie = e.loginAs(t, "bea")
	post("/entornos/produccion/desplegar", url.Values{"cambio": {"1"}})
	post("/entornos/pruebas/desplegar", url.Values{"cambio": {"2"}})
	e.cookie = ana
	old, plain := id("produccion", 1), id("pruebas", 2)

	home := expect(t, e.get(t, "/?trozo=arriba"), http.StatusOK, "/despliegues/"+plain+"/decidir", "Ver lo que retira",
		`href="`+base+`/entornos/produccion#desp-`+old+`"`)
	if strings.Contains(home, "/despliegues/"+old+"/decidir") {
		t.Error("la fila no debe aprobar lo que retira: no lo enseña")
	}
	page := expect(t, e.get(t, base+"/entornos/produccion"), http.StatusOK, `id="desp-`+old+`"`, `name="retira" value="3"`)
	apagadoElPrimero(t, page, "/despliegues/"+old+"/decidir")

	post("/despliegues/"+old+"/decidir", url.Values{"que": {"aprobar"}, "retira": {"3"}})
	var state string
	if err := e.pool(t).QueryRow(ctx, "SELECT state FROM deployments WHERE id = $1", old).Scan(&state); err != nil || state != "autorizado" {
		t.Errorf("tras verlo y aprobar: %q %v", state, err)
	}
}
