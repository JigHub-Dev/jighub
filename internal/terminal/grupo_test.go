package terminal

import (
	"strings"
	"testing"

	"jighub/internal/terminalid"
)

func TestLoQueNoEsUnaOrdenAyudaASeguir(t *testing.T) {
	dir := t.TempDir()
	for _, c := range []struct {
		args   []string
		codigo int
		dice   string
	}{
		{[]string{"propuesta"}, salidaUso, "propuesta ver <org/proyecto>"},
		{[]string{"propuesta", "--help"}, salidaBien, "propuesta unir <org/proyecto>"},
		{[]string{"propuesta", "vre"}, salidaUso, "¿Querías «" + terminalid.Nombre + " propuesta ver»?"},
		{[]string{"isue", "ver"}, salidaUso, "¿Querías «" + terminalid.Nombre + " issue»?"},
		{[]string{"help", "propuesta", "ver"}, salidaBien, "propuesta ver <org/proyecto>"},
		{[]string{"--version"}, salidaBien, terminalid.Nombre + " " + Version},
		{[]string{"clave-secreta-puesta-donde-no-va"}, salidaUso, "No conozco esa orden. Mira:"},
	} {
		code, out, errs := correr(dir, c.args...)
		if code != c.codigo || !strings.Contains(out+errs, c.dice) {
			t.Errorf("%v: salida %d\n%s%s", c.args, code, out, errs)
		}
		if strings.Contains(out+errs, "clave-secreta") {
			t.Errorf("%v: repite lo escrito", c.args)
		}
	}
	// La lista de un grupo no es la ayuda entera.
	if _, out, _ := correr(dir, "propuesta", "--help"); strings.Contains(out, "issue abrir") {
		t.Error("la ayuda de un grupo trae otras órdenes")
	}
}

func TestUnaOrdenMalLlamadaEnsenaSuUsoYSuAyuda(t *testing.T) {
	dir := t.TempDir()
	todas := ordenes()
	for _, c := range []struct {
		args        []string
		orden, dice string
	}{
		{[]string{"propuesta", "ver"}, "propuesta ver", "Faltan argumentos."},
		{[]string{"quien", "clave-secreta-puesta-donde-no-va"}, "quien", "Sobran argumentos."},
		{[]string{"avisos", "cuanto"}, "avisos", "¿Querías «" + terminalid.Nombre + " avisos cuantos»?"},
		{[]string{"avisos", "--no-leido"}, "avisos", "¿Querías «--no-leidos»?"},
		{[]string{"avisos", "--clave-secreta-puesta-donde-no-va"}, "avisos", "no tiene."},
		{[]string{"propuesta", "abrir", "--quitar", "a.go"}, "propuesta abrir", "no tiene la opción --quitar. ¿Querías «--borrar»?"},
		{[]string{"avisos", "--tipo"}, "avisos", "Falta el valor de --tipo."},
		{[]string{"avisos", "--hechos=si"}, "avisos", "--hechos no lleva valor."},
		{[]string{"propuesta", "vre"}, "propuesta ver", "¿Querías «" + terminalid.Nombre + " propuesta ver»?"},
	} {
		o, ok := buscarOrden(todas, c.orden)
		if !ok {
			t.Fatalf("no existe %q", c.orden)
		}
		code, _, errs := correr(dir, c.args...)
		if code != salidaUso || !strings.Contains(errs, c.dice) || !strings.Contains(errs, "Uso: "+usoDe(o)) || !strings.Contains(errs, o.ayuda) {
			t.Errorf("%v: salida %d\n%s", c.args, code, errs)
		}
		if strings.Contains(errs, "clave-secreta") {
			t.Errorf("%v: repite lo escrito", c.args)
		}
	}
}

func TestLasOrdenesDeGHDicenLaDeAqui(t *testing.T) {
	todas := ordenes()
	for escrita, suya := range deGH {
		if _, ok := buscarOrden(todas, strings.Fields(escrita)[0]); ok {
			t.Errorf("%q empieza por una orden de aquí", escrita)
		}
		if _, ok := buscarOrden(todas, escrita); ok {
			t.Errorf("%q ya es una orden", escrita)
		}
		grupo, _ := comienzo(todas, strings.Fields(suya))
		if grupo != len(strings.Fields(suya)) {
			t.Errorf("%q manda a %q, que no existe", escrita, suya)
		}
	}
	code, _, errs := correr(t.TempDir(), "pr", "checkout", "12")
	if code != salidaUso || !strings.Contains(errs, terminalid.Nombre+" propuesta descargar") {
		t.Errorf("pr checkout: %d %s", code, errs)
	}
}
