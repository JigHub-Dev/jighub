package web

import (
	"strings"
	"testing"
)

func TestTopesDeSubidaDichos(t *testing.T) {
	for _, c := range []struct {
		t    uploadTopes
		want string
	}{
		{configTopes(128, 15000), "Admite hasta 128 MB por subida, 15 000 archivos por proyecto, 10 MB por archivo y 10 000 confirmaciones."},
		{configTopes(0, 0), "Admite hasta 10 MB por archivo y 10 000 confirmaciones."},
		{uploadTopes{SubidaMB: 128, ArchivoMB: 7, Archivos: 1_000_000, Confirmaciones: 10000, DejaFuera: true},
			"Admite hasta 128 MB por subida y 1 000 000 archivos por proyecto. Los archivos de más de 7 MB no entran: se quedan fuera y la orden los nombra."},
		{uploadTopes{SubidaMB: 64, ArchivoMB: 7, DejaFuera: true}, "Admite hasta 64 MB por subida. Los archivos de más de 7 MB no entran: se quedan fuera y la orden los nombra."},
	} {
		if got := uploadCaps(c.t); got != c.want {
			t.Errorf("%+v: %q, se esperaba %q", c.t, got, c.want)
		}
	}
}

// Cada rechazo sale con los topes de la instalación, y los que no aplican no salen.
func TestRechazosDeSubidaConSusArreglos(t *testing.T) {
	texto := func(t uploadTopes) string {
		var b strings.Builder
		for _, x := range uploadTroubles(t) {
			b.WriteString(x.Que + " | " + x.Dice + " | " + x.Arreglo + " | " + x.Orden + "\n")
		}
		return b.String()
	}
	todo := texto(uploadTopes{SubidaMB: 99, ArchivoMB: 7, Archivos: 2500, Confirmaciones: 3000, DejaFuera: true})
	for _, want := range []string{"de más de 7 MB", "--strip-blobs-bigger-than 7M", "Más de 2 500 archivos", "pasa de 99 MB", "Más de 3 000 confirmaciones", "sed -n 3000p",
		"git fetch --unshallow", "Archivos de claves", "No hace fallar la subida: esos archivos no entran", "cambia esa clave", "no es un avance directo", "el token no tiene el alcance"} {
		if !strings.Contains(todo, want) {
			t.Errorf("falta %q en:\n%s", want, todo)
		}
	}
	sin := texto(configTopes(0, 0))
	for _, no := range []string{"archivos en alguna confirmación", "La historia empaquetada", "quedan fuera", "se queda fuera"} {
		if strings.Contains(sin, no) {
			t.Errorf("sobra %q en:\n%s", no, sin)
		}
	}
}
