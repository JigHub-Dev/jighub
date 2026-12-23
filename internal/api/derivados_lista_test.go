package api_test

import (
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/proposals"
)

// La red de derivados enseña cuánto le falta a cada uno, y solo los que quien pregunta puede leer.
func TestListaDeDerivadosRespetaLaVisibilidad(t *testing.T) {
	f, jd := conDerivado(t, "private")
	f.withCommunity()
	f.a.SetForks(api.ForkTools{Jig: jigSinCopias{t}, Props: proposals.New(f.pool, f.q, jd, conv.New(f.pool, f.q), nil)})
	const ruta = "/api/v1/projects/acme/abierto/forks"

	code, obj, _, _ := f.get(ruta, "")
	if code != 200 || obj["total"] != float64(0) || len(obj["data"].([]any)) != 0 {
		t.Fatalf("sin cuenta no se ve el derivado privado: %d %v", code, obj)
	}

	code, obj, _, _ = f.get(ruta, f.token(t, f.ana, f.ana, authz.ProjectRead))
	if code != 200 || obj["total"] != float64(1) || obj["up_to_date"] != float64(0) {
		t.Fatalf("ana: %d %v", code, obj)
	}
	row := obj["data"].([]any)[0].(map[string]any)
	if row["project"] != "acme/derivado" || row["behind"] != float64(1) {
		t.Errorf("cortado en @1 con el original en @2: %v", row)
	}
}
