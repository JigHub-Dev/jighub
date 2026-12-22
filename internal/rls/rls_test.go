package rls

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestContextoVacioNoVeNada(t *testing.T) {
	sc := From(context.Background())
	if !sc.None() {
		t.Fatalf("un contexto sin nada debe no ver nada: %+v", sc)
	}
	org, orgs, bypass := sc.settings()
	if org != "" || orgs != "" || bypass != "off" {
		t.Errorf("valores de sesión del contexto vacío = %q %q %q, quiero vacío, vacío, off", org, orgs, bypass)
	}
}

func TestAjustesDeSesion(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	cases := []struct {
		name                  string
		ctx                   context.Context
		org, orgs, bypass     string
		wantNone, wantMaintTo bool
	}{
		{"una organización", WithOrg(context.Background(), a), a.String(), "", "off", false, false},
		{"dos organizaciones", WithOrgs(context.Background(), a, b), "", strings.Join(sortedStrings(a, b), ","), "off", false, false},
		{"la misma dos veces cuenta una", WithOrgs(context.Background(), a, a), a.String(), "", "off", false, false},
		{"nil no es organización", WithOrg(context.Background(), uuid.Nil), "", "", "off", true, false},
		{"mantenimiento", Maintenance(context.Background(), "prueba"), "", "", "on", false, true},
	}
	for _, c := range cases {
		sc := From(c.ctx)
		org, orgs, bypass := sc.settings()
		if org != c.org || orgs != c.orgs || bypass != c.bypass {
			t.Errorf("%s: %q %q %q, quiero %q %q %q", c.name, org, orgs, bypass, c.org, c.orgs, c.bypass)
		}
		if sc.None() != c.wantNone || sc.Maintenance != c.wantMaintTo {
			t.Errorf("%s: None=%v Maintenance=%v", c.name, sc.None(), sc.Maintenance)
		}
	}
}

// Estrechar siempre sustituye: una organización fijada después de mantenimiento ya no es de mantenimiento, y un contexto
// vacío (el que pone la capa web al entrar) borra lo que trajera la petición.
func TestEstrecharSustituye(t *testing.T) {
	a := uuid.New()
	m := Maintenance(context.Background(), "prueba")
	if sc := From(WithOrg(m, a)); sc.Maintenance || sc.Org != a {
		t.Errorf("WithOrg sobre mantenimiento: %+v", sc)
	}
	if sc := From(WithOrgs(m)); !sc.None() {
		t.Errorf("WithOrgs() sobre mantenimiento debe vaciar: %+v", sc)
	}
}

func TestPinFijaLaOrganizacionDeLaPeticion(t *testing.T) {
	a := uuid.New()
	r := Pin(httptest.NewRequest("GET", "/", nil), a)
	if sc := From(r.Context()); sc.Org != a {
		t.Errorf("Pin: %+v", sc)
	}
}

func TestLlaveDistingueContextos(t *testing.T) {
	a, b := uuid.New(), uuid.New()
	keys := map[string]string{}
	for name, ctx := range map[string]context.Context{
		"vacío": context.Background(), "a": WithOrg(context.Background(), a), "b": WithOrg(context.Background(), b),
		"ab": WithOrgs(context.Background(), a, b), "mant": Maintenance(context.Background(), "x"),
	} {
		k := From(ctx).key()
		if prev, dup := keys[k]; dup {
			t.Errorf("%s y %s comparten llave %q: la conexión no se reescribiría al pasar de una a otra", name, prev, k)
		}
		keys[k] = name
	}
}

func sortedStrings(ids ...uuid.UUID) []string {
	var out []string
	for _, o := range From(WithOrgs(context.Background(), ids...)).Orgs() {
		out = append(out, o.String())
	}
	return out
}
