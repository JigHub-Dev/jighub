package pintor

import (
	"reflect"
	"testing"

	"jighub/internal/tope"
)

// Todo lo que tiene tope propio en el servicio, sumado, no pasa de tres cuartas partes de su límite de memoria: con el mínimo
// admitido (el de la instalación) y con límites mayores. Las cifras son las que usa el arranque; las memorias se recorren por
// campos, así una nueva entra sola en la suma.
func TestDeclaredMemoryFits(t *testing.T) {
	for _, limit := range []int64{tope.MinLimit, 896 << 20, 1 << 30, 1536 << 20, 2 << 30, 8 << 30} {
		var caches int64
		v := reflect.ValueOf(tope.CachesFor(limit))
		for i := range v.NumField() {
			caches += v.Field(i).Int()
		}
		for _, goLimit := range []int64{0, 350 << 20, limit / 2} { // sin GOMEMLIMIT, con el de los archivos de despliegue y con uno mayor
			children, heavy := ReservedFor(limit), tope.BudgetFor(goLimit, limit, ReservedFor(limit))
			sum := caches + tope.BodyMemory + children + heavy
			t.Logf("límite %d MiB, de Go %d: memorias %d, cuerpos %d, pintores %d, pesado %d, suma %d de %d", limit>>20, goLimit>>20,
				caches>>20, tope.BodyMemory>>20, children>>20, heavy>>20, sum>>20, tope.Declarable(limit)>>20)
			if sum > limit*75/100 {
				t.Errorf("límite %d MiB, de Go %d: los topes suman %d MiB, más del 75 %% (%d MiB)", limit>>20, goLimit>>20, sum>>20, (limit*75/100)>>20)
			}
			if heavy < tope.MinTotal {
				t.Errorf("límite %d MiB, de Go %d: el hueco pesado queda en %d MiB", limit>>20, goLimit>>20, heavy>>20)
			}
		}
	}
}

// Con el mínimo de una instalación propia hay un pintor; con los 896 MiB de la nuestra, dos.
func TestCuantosPintores(t *testing.T) {
	for limit, want := range map[int64]int{tope.MinLimit: 1, 896 << 20: 2, 1536 << 20: 3, 0: 3} {
		if got := tope.Painters(limit); got != want || ReservedFor(limit) != int64(want)*tope.PainterMemory {
			t.Errorf("límite %d MiB: %d pintores, se esperaban %d", limit>>20, got, want)
		}
	}
}
