package web

import (
	"strings"
	"testing"

	"jighub/internal/config"
	"jighub/internal/jigd"
)

// Sin ningún runner nada está «en cola»: se dice en cada sitio, y el enlace solo lo ve quien puede conectar uno.
func TestSinRunnerNoEstaEnCola(t *testing.T) {
	st := Status{Tip: 3, Unverified: 3, VerifyOn: true, Prueba: jigd.PruebasNadie}
	r := jigd.Record{Tx: 2}
	if got := st.stateOf(r).Detail; got != jigd.SinRunner {
		t.Errorf("cambio: %q", got)
	}
	if got := troncoIntro(st); !strings.HasSuffix(got, jigd.SinRunner) {
		t.Errorf("tronco: %q", got)
	}
	if got := porQueSinProbar(st); got != ", no hay ningún runner conectado" {
		t.Errorf("banda del tronco: %q", got)
	}
	if _, _, got := positionTxt(jigd.Coverage{Tx: 2, Position: "after_green"}, &st); got != jigd.SinRunner {
		t.Errorf("pestaña Pruebas: %q", got)
	}
	if got := BadgeFor(st).Value; got != "sin probar, sin runner" {
		t.Errorf("insignia: %q", got)
	}
	if b := pintado(t, statusStrip(ProjectRef{}, st)); !strings.Contains(b, "sin runner") {
		t.Errorf("franja: %s", b)
	}

	// Con quien pruebe sí hay turno; con la verificación apagada, conectar un runner no arregla nada.
	cola := st
	cola.Prueba = jigd.PruebasSolas
	if got := cola.stateOf(r).Detail; !strings.HasPrefix(got, "En cola") {
		t.Errorf("con runner: %q", got)
	}
	apagada := st
	apagada.VerifyOn = false
	if got := apagada.stateOf(r).Detail; got != jigd.SinVerificacion {
		t.Errorf("verificación apagada: %q", got)
	}

	// Con todo cubierto, el verde sigue siendo verdad aunque ya no haya runner.
	alDia := Status{Tip: 3, Green: 3, VerifyOn: true, Prueba: jigd.PruebasNadie}
	if alDia.pendienteSinRunner() || BadgeFor(alDia).Value != "verde @3" {
		t.Errorf("al día: %+v", BadgeFor(alDia))
	}
}

func TestParaMirarDiceQueNadieLoProbara(t *testing.T) {
	const enlace = ">Conectar una máquina</a>"
	vista := func(puede bool) string {
		return pintado(t, inboxPreview(InboxVM{Selected: &InboxItem{}, Preview: &InboxPreview{SinPruebas: jigd.SinRunner, PuedeConectar: puede}}))
	}
	if b := vista(true); !strings.Contains(b, jigd.SinRunner) || !strings.Contains(b, enlace) {
		t.Errorf("quien puede conectar: %s", b)
	}
	if b := vista(false); !strings.Contains(b, jigd.SinRunner) || strings.Contains(b, enlace) {
		t.Errorf("quien no puede: %s", b)
	}
}

// Donde no se puede conectar ninguna máquina no se habla de runners: se dice eso y qué es el verde.
func TestSinConexionNoHablaDeRunners(t *testing.T) {
	st := Status{Tip: 3, Unverified: 3, VerifyOn: true, Prueba: jigd.PruebasNadie, SinConexion: true}
	_, _, pruebas := positionTxt(jigd.Coverage{Tx: 2, Position: "after_green"}, &st)
	for sitio, got := range map[string]string{"cambio": st.stateOf(jigd.Record{Tx: 2}).Detail, "tronco": troncoIntro(st), "pestaña Pruebas": pruebas} {
		if !strings.HasSuffix(got, jigd.SinMaquinas) || strings.Contains(got, "runner") {
			t.Errorf("%s: %q", sitio, got)
		}
	}
	franja := pintado(t, statusStrip(ProjectRef{}, st))
	if !strings.Contains(franja, "no se pueden conectar máquinas de pruebas") || !strings.Contains(franja, jigd.QueEsVerde) || strings.Contains(franja, "runner") {
		t.Errorf("franja: %s", franja)
	}
	if got := porQueSinProbar(st); strings.Contains(got, "runner") {
		t.Errorf("banda del tronco: %q", got)
	}
	if got := BadgeFor(st).Value; got != "sin probar" {
		t.Errorf("insignia: %q", got)
	}
	nube := &Server{cfg: config.Config{Mode: config.ModeCloud}}
	if !nube.jigAccess().unreachable() || (&Server{}).jigAccess().unreachable() {
		t.Error("solo la nube sin jigd expuesto queda sin conexión")
	}
}

// Un jig anterior a @234 no manda `check_skipped`: queda el aviso de siempre.
func TestAvisoAlEntrarSinComprobar(t *testing.T) {
	if got := flashAlEntrar("edit-entro", ""); got != "edit-entro" {
		t.Errorf("jig anterior: %q", got)
	}
	for _, why := range []string{"host_only", "server_exec_off", "no_check_declared"} {
		code := flashAlEntrar("edit-entro", why)
		if f := flashTexts[code]; f[0] != "info" || f[1] == "" || !warnedOK[code] {
			t.Errorf("%s: %q %v", why, code, f)
		}
	}
}
