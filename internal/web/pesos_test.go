package web

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/imaging"
	"jighub/internal/issueimport"
	"jighub/internal/jobs"
	"jighub/internal/mcpsrv"
	"jighub/internal/pintor"
	"jighub/internal/proposals"
	"jighub/internal/tope"
)

// En el servidor que se despliega (MemoryMax, con los procesos de pintar apartados) toda operación pesada, con lo menos y con lo
// más que puede apartar, cabe alguna vez: ninguna contesta siempre «demasiado grande». Los pesos salen de las mismas funciones
// que usan las rutas; no hace falta base de datos.
func TestEveryHeavyWorkFits(t *testing.T) {
	before := tope.Heavy.Total()
	defer tope.Heavy.SetTotal(before)
	totals := []int64{tope.MinTotal} // lo menos que acepta el arranque a mano
	for _, limit := range []int64{512 << 20, 768 << 20} {
		for _, goLimit := range []int64{0, 350 << 20} { // sin GOMEMLIMIT y con el de los archivos de despliegue
			totals = append(totals, tope.BudgetFor(goLimit, limit, pintor.ReservedFor(limit)))
		}
	}
	for _, total := range totals {
		tope.Heavy.SetTotal(total)
		t.Logf("reparto de %d MiB, fondo de peticiones %d", total>>20, tope.Heavy.Max()>>20)
		person := authz.WithActor(context.Background(), func() authz.Actor { return authz.Actor{ID: uuid.New()} })
		check := func(ctx context.Context, weights []tope.Weight) {
			for _, w := range weights {
				for _, bytes := range []int64{w.Min, w.Max} {
					m := tope.NewMemory(total)
					if _, _, err := m.TryReserve(ctx, bytes); err != nil {
						t.Errorf("reparto %d MiB, %s: %d MiB no caben nunca (%v)", total>>20, w.Name, bytes>>20, err)
					}
				}
			}
		}
		check(person, memoryWeights())
		// Importar y migrar no van a la parte de nadie: juntas todas las que pueden correr dejan libre al menos la mitad.
		if held := int64(issueimport.Concurrent * issueimport.Memory); held > tope.Heavy.Max()/2 {
			t.Errorf("reparto %d MiB: importar aparta %d MiB de %d", total>>20, held>>20, tope.Heavy.Max()>>20)
		}
		check(person, proposals.MemoryWeights(tope.Heavy.Max(), 12<<20, 4<<20))
		check(person, mcpsrv.MemoryWeights())
		check(person, []tope.Weight{{Name: "decodificar una imagen subida", Min: 1 << 20, Max: imaging.MaxCost}})
		check(context.Background(), jobs.MemoryWeights())
	}
}
