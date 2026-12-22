package analysis

import (
	"runtime"
	"strings"
	"testing"
)

// Un resultado con millones de objetos vacíos no puede gastar mucha más memoria que lo que la API aparta para leer un informe:
// comprimido son unas decenas de KiB.
func TestSARIFListaGiganteNoMultiplicaLaMemoria(t *testing.T) {
	for name, body := range map[string]string{
		"locations":    `"locations":[` + strings.Repeat("{},", 10_000_000) + `{}]`,
		"suppressions": `"suppressions":[` + strings.Repeat(`{"status":"x"},`, 2_000_000) + `{"status":"x"}]`,
	} {
		t.Run(name, func(t *testing.T) {
			doc := `{"version":"2.1.0","runs":[{"tool":{"driver":{"name":"x"}},"results":[{` + body + `}]}]}`
			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			_, err := ParseSARIF(strings.NewReader(doc), "")
			runtime.ReadMemStats(&after)
			got := (after.TotalAlloc - before.TotalAlloc) >> 20
			t.Logf("informe de %d MiB: %d MiB reservados, montón %d MiB, error %v", len(doc)>>20, got, after.HeapSys>>20, err)
			if got > 400 {
				t.Fatalf("leer %d MiB de SARIF reservó %d MiB", len(doc)>>20, got)
			}
		})
	}
}
