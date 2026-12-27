package web

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vtrabajo"
)

// Lo que se dice de un `fixes` pendiente sale de lo que se decidió al entrar el cambio; lo que se anuncia de los próximos, de
// quién prueba ahora.
func TestFixesTexts(t *testing.T) {
	for quien, want := range map[jigd.Pruebas]string{
		jigd.PruebasSolas: "pasa las pruebas", jigd.PruebasAlConectar: "pasa las pruebas",
		jigd.PruebasAMano: "al entrar ese cambio en el tronco", jigd.PruebasNadie: "al entrar ese cambio en el tronco",
		jigd.PruebasNoSeSabe: "queda enlazado con el issue",
	} {
		if got := vtrabajo.FixesCierra(context.Background(), quien); !strings.Contains(got, want) {
			t.Errorf("quién %d: %q no dice %q", quien, got, want)
		}
	}
	for when, want := range map[string][2]string{
		issues.CierraConVerde:   {"al llegar a @verde", "espera @verde"},
		issues.CierraPrevio:     {"al llegar a @verde", "espera @verde"},
		issues.CierraAlEntrar:   {"al entrar en el tronco", "al entrar en el tronco"},
		issues.CierraSinDecidir: {"dice arreglarlo", "aún no se ha cerrado"},
	} {
		land := vtrabajo.LandIssueText(context.Background(), issues.LandIssue{Rel: "fixes", State: "pending", CloseWhen: when})
		link := vtrabajo.LandLinkText(context.Background(), issues.LandLink{Rel: "fixes", State: "pending", CloseWhen: when})
		if !strings.Contains(land, want[0]) || !strings.Contains(link, want[1]) {
			t.Errorf("%s: %q y %q", when, land, link)
		}
	}
}

// El botón de cerrar sin las pruebas: solo a quien puede cerrar y solo cuando el verde no va a llegar solo.
func TestIssueCanCloseByHand(t *testing.T) {
	vm := func(triage, canClose, locked bool, when string, quien jigd.Pruebas) vbase.IssueVM {
		return vbase.IssueVM{
			Issue: issues.Issue{State: "open", Locked: locked}, Perms: vbase.IssuePerms{Triage: triage}, CanClose: canClose,
			Lands:  []issues.LandLink{{Tx: 1, Rel: "fixes", State: "pending", CloseWhen: when}},
			Espera: map[string]vbase.EsperaPruebas{"": {Prueba: quien}},
		}
	}
	for name, c := range map[string]struct {
		vm   vbase.IssueVM
		want bool
	}{
		"antiguo":                 {vm(true, true, false, issues.CierraPrevio, jigd.PruebasSolas), true},
		"máquina ausente mucho":   {vm(false, true, false, issues.CierraConVerde, jigd.PruebasNadie), true},
		"pruebas solas":           {vm(true, true, false, issues.CierraConVerde, jigd.PruebasSolas), false},
		"la máquina va a volver":  {vm(true, true, false, issues.CierraConVerde, jigd.PruebasAlConectar), false},
		"al entrar":               {vm(true, true, false, issues.CierraAlEntrar, jigd.PruebasNadie), false},
		"sin permiso":             {vm(false, false, false, issues.CierraPrevio, jigd.PruebasNadie), false},
		"autor con bloqueo (D36)": {vm(false, true, true, issues.CierraPrevio, jigd.PruebasNadie), false},
		"triaje con bloqueo":      {vm(true, true, true, issues.CierraPrevio, jigd.PruebasNadie), true},
	} {
		if got := vtrabajo.IssueCanCloseByHand(c.vm); got != c.want {
			t.Errorf("%s: %t", name, got)
		}
	}
}
