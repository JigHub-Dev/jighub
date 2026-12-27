package web

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/idioma"
)

func TestTopesDeSubidaDichos(t *testing.T) {
	for _, c := range []struct {
		t    uploadTopes
		want string
	}{
		{configTopes(128, 15000), "Un proyecto admite hasta 15 000 archivos. Al subir a un proyecto vacío, los archivos de más de 10 MB no entran: se quedan fuera y la orden los nombra."},
		{uploadTopes{SubidaMB: 64, ArchivoMB: 7}, "Al subir a un proyecto vacío, los archivos de más de 7 MB no entran: se quedan fuera y la orden los nombra."},
	} {
		if got := uploadCaps(idioma.Con(context.Background(), "es"), c.t); got != c.want {
			t.Errorf("%+v: %q, se esperaba %q", c.t, got, c.want)
		}
	}
}

// Cada rechazo sale con los topes de la instalación, y los que no aplican no salen.
func TestRechazosDeSubidaConSusArreglos(t *testing.T) {
	texto := func(t uploadTopes) string {
		var b strings.Builder
		for _, x := range uploadTroubles(idioma.Con(context.Background(), "es"), t) {
			b.WriteString(x.Que + " | " + x.Dice + " | " + x.Arreglo + " | " + x.Orden + "\n")
		}
		return b.String()
	}
	todo := texto(uploadTopes{SubidaMB: 99, ArchivoMB: 7, Archivos: 2500, Confirmaciones: 3000})
	for _, want := range []string{"de más de 7 MB", "--strip-blobs-bigger-than 7M", "Más de 2 500 archivos", "pesa más de 99 MB", "Más de 3 000 confirmaciones", "sed -n 3000p",
		"git fetch --unshallow", "Archivos de claves", "No hace fallar la subida: se quedan fuera", "cambia esa clave", "no es un avance directo", "el token no tiene el alcance"} {
		if !strings.Contains(todo, want) {
			t.Errorf("falta %q en:\n%s", want, todo)
		}
	}
	sin := texto(configTopes(0, 0))
	for _, no := range []string{"archivos en alguna confirmación", "van en un paquete"} {
		if strings.Contains(sin, no) {
			t.Errorf("sobra %q en:\n%s", no, sin)
		}
	}
}
