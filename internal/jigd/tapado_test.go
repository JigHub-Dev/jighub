package jigd

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/tapado"
)

// Lo leído de jig lleva las claves tapadas solo a quien no es miembro, y su caché va aparte.
func TestElMotivoLeidoSeTapaAQuienNoEsMiembro(t *testing.T) {
	// Con forma de clave de verdad: las pruebas externas de este paquete enlazan internal/claves y manda su detector.
	const clave = "AKIA" + "Q7RXM2PL9KD4WZTN"
	c := fakeJigd(t, func(string, map[string]any) (any, *Error) {
		return map[string]any{"records": []any{map[string]any{"tx": 3, "motive": "usa " + clave, "task": "rotar " + clave, "agent": clave}}}, nil
	})
	antes := tapado.Puesto()
	if !antes {
		tapado.Registrar(func(s string) string { return strings.ReplaceAll(s, clave, "[clave tapada: x]") })
		t.Cleanup(func() { tapado.Registrar(func(s string) string { return s }) })
	}
	fuera := false
	c.SetTapado(func(context.Context, string) bool { return fuera })
	leer := func(ctx context.Context) Record {
		t.Helper()
		res, err := c.Log(ctx, "p", 1, 3, 10)
		if err != nil || len(res.Records) != 1 {
			t.Fatal(res, err)
		}
		return res.Records[0]
	}
	if r := leer(context.Background()); r.Motive != "usa "+clave {
		t.Fatalf("un miembro ve el original: %q", r.Motive)
	}
	fuera = true
	if r := leer(context.Background()); strings.Contains(r.Motive+r.Task, clave) || r.Agent != clave {
		t.Fatalf("de fuera: %q %q %q", r.Motive, r.Task, r.Agent)
	}
	if r := leer(tapado.ComoSistema(context.Background())); r.Motive != "usa "+clave {
		t.Fatalf("lo que se indexa no se tapa: %q", r.Motive)
	}
	if v := c.Vista(context.Background(), "p"); v != "|tapado" {
		t.Fatalf("la caché de quien no es miembro va aparte: %q", v)
	}
}
