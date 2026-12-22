package web

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// Ataque: entradas grandes hasta llenar la memoria.
func TestCacheAttackBytes(t *testing.T) {
	c := newCache(512)
	type entry struct{ lines []string }
	for i := range 500 {
		c.put(fmt.Sprint("a", i), entry{lines: []string{strings.Repeat("x", 1<<20)}}, time.Minute)
		_, _ = memo(c, fmt.Sprint("b", i), time.Minute, func() (map[string][]byte, error) {
			return map[string][]byte{"f": make([]byte, 1<<20)}, nil
		})
	}
	if c.bytes > maxCacheBytes || len(c.m) > maxCacheBytes>>20 {
		t.Fatalf("%d bytes en %d entradas", c.bytes, len(c.m))
	}
	before := c.bytes
	c.put("enorme", make([]byte, maxCacheBytes), time.Minute)
	if _, ok := peek[[]byte](c, "enorme"); ok || c.bytes != before {
		t.Fatal("una entrada enorme no se guarda")
	}
	c.drop("a", "b")
	if c.bytes != 0 || len(c.m) != 0 {
		t.Fatalf("quedan %d bytes en %d entradas", c.bytes, len(c.m))
	}
}
