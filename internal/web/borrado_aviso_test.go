package web

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Lo que se dice tras borrar según lo que contesta `project_delete`. Sea cual sea la forma, se lee sin error: el proyecto ya está
// borrado.
func TestElAvisoDeBorradoDiceQueQuedo(t *testing.T) {
	const gone, unknown = "no se puede recuperar", "No pudimos confirmar la copia"
	until := "hasta el " + fechaLarga(time.UnixMilli(1798891200000))
	for _, c := range []struct {
		name, reply, want, not string
	}{
		{"objeto", `{"backup":{"bytes":120,"expires_ms":1798891200000},"backup_skipped":null,"warnings":[]}`, until, gone},
		{"objeto sin caducidad", `{"backup":{"bytes":120,"expires_ms":null},"backup_skipped":null}`, "sin fecha de caducidad", unknown},
		{"nulo sin sitio", `{"backup":null,"backup_skipped":"over_cap","warnings":[]}`, gone, until},
		{"campo ausente", `{"warnings":[]}`, unknown, until},
		{"texto de un jig anterior", `{"backup":"/jig/b/x","warnings":[]}`, unknown, until},
		{"formas inesperadas", `{"backup":7,"backup_skipped":true,"warnings":"x"}`, unknown, until},
	} {
		var res jigd.Deleted
		if err := json.Unmarshal([]byte(c.reply), &res); err != nil {
			t.Fatalf("%s: un borrado hecho no puede dar error: %v", c.name, err)
		}
		got := deletedNotice("x", res)
		if !strings.Contains(got, c.want) || strings.Contains(got, c.not) {
			t.Errorf("%s: %q", c.name, got)
		}
	}
}

// Un derivado lleva el título de su original: el aviso lo nombra por su dirección, para que no parezca que se borró el otro.
func TestElAvisoDeBorradoNoConfundeElDerivadoConElOriginal(t *testing.T) {
	if got := deletedName("fuera", store.Project{Name: "Casa", Slug: "casa-ana"}); got != "fuera/casa-ana" {
		t.Errorf("derivado: %q", got)
	}
	if got := deletedName("equipo", store.Project{Name: "casa", Slug: "casa"}); got != "casa" {
		t.Errorf("sin título propio: %q", got)
	}
}
