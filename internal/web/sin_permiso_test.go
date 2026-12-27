package web_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/onboarding"
	"jighub/internal/store"
)

// sinPermiso deja una sesión de «beto», una cuenta que no está en ninguna organización.
func sinPermiso(t *testing.T) (*env, store.User) {
	t.Helper()
	e := newEnv(t)
	e.login(t)
	u, err := e.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, u.ID)
	return e, u
}

func TestSinOrganizacionLaListaDiceLaCuentaYQueHacer(t *testing.T) {
	e, _ := sinPermiso(t)
	b := expect(t, e.get(t, "/proyectos"), http.StatusOK, "Tu cuenta @beto no está en ninguna organización", "puedes abrir issues, comentar y proponer cambios", "derivar un proyecto necesitas", "Pide una invitación", "«Salir»")
	if strings.Contains(b, "Nuevo proyecto</") || strings.Contains(b, "Crea uno desde cero") {
		t.Error("no tiene dónde crear: no se le ofrece crear")
	}
	expect(t, e.get(t, "/orgs"), http.StatusOK, "No eres de ninguna organización", "Entraste como @beto")
}

func TestMiembroSinProyectosNiPermisoDeCrearNoVeElBotonDeCrear(t *testing.T) {
	e, u := sinPermiso(t)
	if err := e.q.AddOrgMember(context.Background(), store.AddOrgMemberParams{OrgID: mustOrg(t, e).ID, UserID: u.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	b := expect(t, e.get(t, "/proyectos"), http.StatusOK, "No ves ningún proyecto", "Entraste como @beto")
	if strings.Contains(b, "no está en ninguna organización") || strings.Contains(b, "Crea uno desde cero") {
		t.Error("es miembro y no puede crear")
	}
}

func TestNuevoNoSugiereCrearUnaOrganizacionAQuienNoPuede(t *testing.T) {
	e, _ := sinPermiso(t)
	svc, err := onboarding.New(e.pl, fakeJigd(t, t.TempDir()), authz.New(e.q), make([]byte, 32), onboarding.Settings{WorkDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	e.srv.SetOnboarding(svc)
	for _, path := range []string{"/nuevo", "/nuevo/plantilla"} {
		b := expect(t, e.get(t, path), http.StatusOK, "No tienes dónde crearlo", "las crea quien administra la instalación", "Entraste como @beto")
		if strings.Contains(b, "Crea la tuya") {
			t.Errorf("%s: sugiere crear una organización", path)
		}
	}
}

// Sobre un proyecto público, quien no tiene dónde dejar un derivado no lee que es por no ser público, y puede proponer igual.
func TestDerivarUnPublicoSinDondeCrearOfreceProponer(t *testing.T) {
	e, _ := sinPermiso(t)
	e.sql(t, `UPDATE projects SET visibility = 'public' WHERE slug = 'jig'`)
	b := expect(t, e.get(t, "/equipo/jig/derivar"), http.StatusOK, "No tienes dónde crearlo", "Entraste como @beto", "Proponer sin derivar", `/equipo/jig/propuestas/nueva`)
	if strings.Contains(b, "Lo que no es público") {
		t.Error("el proyecto es público")
	}
	expect(t, e.get(t, "/equipo/jig/propuestas/nueva"), http.StatusOK, "Proponer el cambio")
}

// Lo privado ajeno y lo inexistente dicen lo mismo: solo cambia con quién se entró.
func TestElNoEstaDiceLaCuentaSinDelatarLoPrivado(t *testing.T) {
	e, _ := sinPermiso(t)
	var detalles []string
	for _, path := range []string{"/equipo/jig/", "/equipo/no-existe/", "/orgs/equipo/proyectos", "/orgs/no-existe/proyectos"} {
		b := expect(t, e.get(t, path), http.StatusNotFound, "tu cuenta @beto no tiene acceso", "«Salir»")
		_, frase, _ := strings.Cut(b, "La dirección no existe")
		frase, _, _ = strings.Cut(frase, "</p>")
		detalles = append(detalles, frase)
	}
	for _, d := range detalles[1:] {
		if d != detalles[0] {
			t.Errorf("la frase cambia entre lo privado y lo inexistente: %q / %q", detalles[0], d)
		}
	}
}
