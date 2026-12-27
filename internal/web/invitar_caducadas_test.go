package web_test

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

// Los enlaces caducados se ven con su fecha y «Enlace nuevo» los repite; quien no puede invitar ni los ve ni los renueva.
func TestEnlaceCaducadoSeVeYSeRenuevaSoloQuienPuede(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ana := e.cookie
	path := enlaceDeProyecto(t, e, "contributor")
	if _, err := e.pl.Exec(context.Background(), `UPDATE org_invitations SET expires_at = now() - interval '1 day', created_at = now() - interval '8 days'`); err != nil {
		t.Fatal(err)
	}
	page := expect(t, e.get(t, "/equipo/jig/ajustes/acceso"), 200, "Caducó el", "Caducado", "Enlace nuevo", "para Eva")
	m := regexp.MustCompile(`/ajustes/acceso/enlaces/([0-9a-f-]{36})/renovar`).FindStringSubmatch(page)
	if m == nil {
		t.Fatal("falta el botón de enlace nuevo")
	}
	renew := "/equipo/jig/ajustes/acceso/enlaces/" + m[1] + "/renovar"

	beto := e.addUser(t, "beto", "reader", false)
	e.sessionFor(t, beto.ID)
	for _, p := range []string{renew, "/orgs/equipo/invitaciones/" + m[1] + "/renovar"} {
		w := e.cpost(t, p, nil)
		if w.Code == http.StatusOK || enlaceRe.MatchString(w.Body.String()) {
			t.Fatalf("%s: quien no invita no recibe un enlace: %d", p, w.Code)
		}
	}
	if b := body(e.get(t, "/equipo/jig/ajustes/acceso")); strings.Contains(b, "para Eva") || strings.Contains(b, "/renovar") {
		t.Fatal("quien no invita no ve los enlaces")
	}

	e.cookie = ana
	b := expect(t, e.cpost(t, renew, nil), 200, "Copia el enlace ahora", "para Eva")
	n := enlaceRe.FindStringSubmatch(b)
	if n == nil || n[1] == path {
		t.Fatalf("falta el enlace nuevo: %.600s", b)
	}
	if strings.Contains(b, m[1]) || strings.Contains(b, "Caducó el") {
		t.Fatal("el anterior ya no sale")
	}
	if again := expect(t, e.get(t, "/equipo/jig/ajustes/acceso"), 200); strings.Contains(again, n[1]) {
		t.Fatal("el enlace solo se enseña al crearlo")
	}
}

// En la nube, la invitación caducada se ve con su fecha y se repite con un botón; el aviso dice dónde aceptarla.
func TestInvitaciónCaducadaSeVeYSeRepite(t *testing.T) {
	e := newCloudEnv(t)
	e.login(t)
	ana := e.cookie
	beto := e.addUser(t, "beto", "", false)
	ctx := context.Background()
	w := e.cpost(t, "/orgs/equipo/miembros", url.Values{"usuario": {"beto"}, "rol": {"reader"}})
	expect(t, e.follow(t, w, "/orgs/equipo/miembros"), 200, "Invitaste a @beto", "no se envía correo", "/orgs#invitaciones")
	if _, err := e.pl.Exec(ctx, `UPDATE org_member_invites SET expires_at = now() - interval '1 day'`); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/orgs/equipo/miembros"), 200, "Caducó el", "Volver a invitar", "@beto")

	caro := e.addUser(t, "caro", "reader", false)
	e.sessionFor(t, caro.ID)
	if b := body(e.get(t, "/orgs/equipo/miembros")); strings.Contains(b, "Volver a invitar") || strings.Contains(b, "Caducó el") {
		t.Fatal("quien no invita no ve las invitaciones")
	}

	e.cookie = ana
	w = e.cpost(t, "/orgs/equipo/miembros", url.Values{"usuario": {"beto"}, "rol": {"reader"}})
	if b := expect(t, e.follow(t, w, "/orgs/equipo/miembros"), 200, "Invitaste a @beto", "Retirar"); strings.Contains(b, "Volver a invitar") {
		t.Fatal("repetida, la caducada ya no sale")
	}
	if rows, err := e.q.ListMyMemberInvites(ctx, beto.ID); err != nil || len(rows) != 1 {
		t.Fatalf("queda una vigente: %+v %v", rows, err)
	}
}
