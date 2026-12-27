package tapado

import (
	"strconv"
	"strings"
	"testing"
)

// Lo ya revisado no vuelve al detector, sale igual que la primera vez, y un detector nuevo empieza de cero.
func TestLoRevisadoSeRecuerda(t *testing.T) {
	antes, habia := detector, puesto
	defer func() { detector, puesto = antes, habia; olvidar() }()
	veces := 0
	Registrar(func(s string) string {
		veces++
		return strings.ReplaceAll(s, "clave", "[tapada]")
	})
	for range 3 {
		if got := Texto("una clave aquí"); got != "una [tapada] aquí" {
			t.Fatalf("tapado: %q", got)
		}
		if got := Texto("nada que ver"); got != "nada que ver" {
			t.Fatalf("limpio: %q", got)
		}
	}
	if veces != 2 {
		t.Errorf("el detector corrió %d veces para dos textos", veces)
	}
	Registrar(func(s string) string { return "otra" })
	if got := Texto("nada que ver"); got != "otra" {
		t.Errorf("con otro detector sigue lo viejo: %q", got)
	}
}

// Lo que se guarda no pasa del tope por muchos textos distintos que lleguen.
func TestLoRevisadoTieneTope(t *testing.T) {
	antes, habia := detector, puesto
	defer func() { detector, puesto = antes, habia; olvidar() }()
	Registrar(func(s string) string { return s + "!" })
	largo := strings.Repeat("x", 1000)
	for i := range 3 * memoTope / 1000 {
		Texto(largo + strconv.Itoa(i))
	}
	memo.Lock()
	defer memo.Unlock()
	total := 0
	for _, m := range []map[[32]byte]revisado{memo.nueva, memo.vieja} {
		for _, r := range m {
			total += memoFicha + len(r.tapado)
		}
	}
	if total > 2*memoTope {
		t.Errorf("guarda %d bytes, y el tope son %d", total, 2*memoTope)
	}
}
