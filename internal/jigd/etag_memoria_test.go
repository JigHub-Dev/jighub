package jigd

import (
	"fmt"
	"strings"
	"testing"
)

// La clave lleva los argumentos de la lectura (una ruta larga la pone quien pide): cuenta en el tope como el cuerpo.
func TestETagCacheCountsKeys(t *testing.T) {
	tr := &netTransport{etags: map[string]cachedRead{}}
	long := strings.Repeat("a/", 16<<10)
	for i := range 5000 {
		key := fmt.Sprintf("cat\x00%d%s", i, long)
		tr.store(key, "e", []byte("x"))
		tr.store(key, "e", []byte("xy")) // repetir una clave no la cuenta dos veces
	}
	total := 0
	for k, c := range tr.etags {
		total += len(k) + len(c.body)
	}
	if total != tr.size || total > maxETagBytes {
		t.Fatalf("guardado %d, anotado %d, tope %d", total, tr.size, maxETagBytes)
	}
}
