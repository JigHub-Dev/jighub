package lockfile

import (
	"context"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// Un archivo de bloqueo bajo el tope de tamaño, lleno de entradas vacías, no puede gastar muchas veces lo que ocupa.
func TestArchivoDeBloqueoDeEntradasVaciasNoMultiplicaLaMemoria(t *testing.T) {
	fill := func(head, tail, sep string, entry func(int) string) []byte {
		var b strings.Builder
		b.WriteString(head)
		for i := 0; b.Len() < MaxBytes-1024; i++ {
			if i > 0 {
				b.WriteString(sep)
			}
			b.WriteString(entry(i))
		}
		b.WriteString(tail)
		return []byte(b.String())
	}
	for name, data := range map[string][]byte{
		"package-lock.json":   fill(`{"packages":{`, `}}`, ",", func(i int) string { return `"` + strconv.FormatInt(int64(i), 36) + `":{}` }),
		"Pipfile.lock":        fill(`{"default":{`, `}}`, ",", func(i int) string { return `"` + strconv.FormatInt(int64(i), 36) + `":{}` }),
		"npm-shrinkwrap.json": fill(`{"packages":{`, `}}`, ",", func(i int) string { return `"` + strconv.FormatInt(int64(i), 36) + `":null` }),
		"Cargo.lock":          fill("", "", "", func(int) string { return "[[package]]\n" }),
		"poetry.lock":         fill("", "", "", func(int) string { return "[[package]]\n" }),
		"composer.lock":       fill(`{"packages":[`, `]}`, ",", func(int) string { return "{}" }),
	} {
		t.Run(name, func(t *testing.T) {
			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			f, err := Parse(context.Background(), name, data)
			runtime.ReadMemStats(&after)
			got := (after.TotalAlloc - before.TotalAlloc) >> 20
			t.Logf("%d MiB: %d MiB reservados, montón %d MiB, %d paquetes, error %v", len(data)>>20, got, after.HeapSys>>20, len(f.Packages), err)
			if got > 300 {
				t.Fatalf("leer %d MiB reservó %d MiB", len(data)>>20, got)
			}
		})
	}
}
