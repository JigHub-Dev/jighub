package web

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/releases"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcomunidad"
)

// Una lista vacía no dice «nadie» cuando la cifra de al lado cuenta a alguien.
func TestLaListaVaciaNoContradiceLaCifra(t *testing.T) {
	const nadie = "Nadie la sigue todavía."
	for _, c := range []struct {
		total   int
		ocultos bool
		quiere  string
	}{
		{0, false, nadie},
		{0, true, nadie},
		{2, true, "Con los agentes ocultos no queda nadie que mostrar."},
		{2, false, "Ninguna de esas cuentas se puede mostrar aquí."},
	} {
		if got := vbase.EmptyPeople(c.total, c.ocultos, nadie); got != c.quiere {
			t.Errorf("emptyPeople(%d, %v) = %q", c.total, c.ocultos, got)
		}
	}
}

func TestLaPresentacionDiceDeQuienHabla(t *testing.T) {
	if got := vcomunidad.PinSource("org"); strings.Contains(got, "tus organizaciones") {
		t.Errorf("una organización solo fija lo suyo: %q", got)
	}
	if got := vcomunidad.PinSource("agent"); !strings.Contains(got, "su responsable") {
		t.Errorf("agente: %q", got)
	}
	if got := vcomunidad.ReadmeHint(vcomunidad.ProfileEditVM{Kind: "agent", Handle: "robot"}); !strings.Contains(got, "el agente sea miembro") || strings.Contains(got, "de tu perfil") {
		t.Errorf("el README de un agente: %q", got)
	}
}

func TestElFiltroPorTipoNoHablaDeUnaCuenta(t *testing.T) {
	if got := vcomunidad.ActivityEmptyHelp(vcomunidad.ActivityVM{Filtered: true, Kind: "agente"}); strings.Contains(got, "Esa cuenta") {
		t.Errorf("sin cuenta elegida: %q", got)
	}
	if got := vcomunidad.ActivityEmptyHelp(vcomunidad.ActivityVM{Filtered: true, Who: "beto"}); !strings.Contains(got, "Esa cuenta") {
		t.Errorf("con cuenta elegida: %q", got)
	}
}

// Con lands de hace más de un año el calendario está vacío y las cifras no: no es un perfil sin actividad.
func TestElPerfilConLandsViejosNoDiceQueNoHayActividad(t *testing.T) {
	vm := vbase.PublicProfileVM{}
	vm.Stats.Lands, vm.Stats.Kept = 3, 3
	var b strings.Builder
	if err := vcomunidad.ProfileSummary(vm).Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	if out := b.String(); strings.Contains(out, "Todavía no hay actividad") || !strings.Contains(out, "3 cambios siguen") {
		t.Errorf("resumen: %s", out)
	}
}

func TestElFeedDeVersionesDiceUnCambio(t *testing.T) {
	rel := releases.Release{Tag: "v1"}
	rel.Summary.Total = 1
	if got := (&Server{}).atomEntryOf(context.Background(), "http://localhost", rel).Summary; !strings.Contains(got, ": 1 cambio.") {
		t.Errorf("resumen: %q", got)
	}
}
