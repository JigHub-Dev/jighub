package obs

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"
)

// El método lo elige quien hace la petición: por muchos que invente y largos que sean, el mapa solo tiene constantes.
func TestInventedMethodsDoNotGrowTheMap(t *testing.T) {
	r := NewRegistry()
	long := strings.Repeat("X", 4<<10)
	for i := range 20000 {
		m := fmt.Sprintf("M%d%s", i, long)
		r.Observe(m, 404, time.Millisecond)
		r.ObserveStream(m, 200)
	}
	known := []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"}
	for _, m := range known {
		r.Observe(strings.Clone(m), 200, time.Millisecond)
	}
	want := map[[2]string]uint64{{"otro", "4xx"}: 20000, {"otro", "2xx"}: 20000}
	for _, m := range known {
		want[[2]string{m, "2xx"}] = 1
	}
	if len(r.reqs) != len(want) {
		t.Fatalf("series: %d, quería %d", len(r.reqs), len(want))
	}
	for k, n := range want {
		if r.reqs[k] != n {
			t.Errorf("%v = %d, quería %d", k, r.reqs[k], n)
		}
	}
	var b bytes.Buffer
	r.Write(&b, "v1", nil)
	if strings.Contains(b.String(), "XXXX") || b.Len() > 8<<10 {
		t.Fatalf("la salida de métricas lleva lo inventado (%d bytes)", b.Len())
	}
}
