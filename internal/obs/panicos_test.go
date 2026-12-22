package obs

import (
	"strings"
	"testing"
)

func TestRescue(t *testing.T) {
	var failed error
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer Rescue("prueba", &failed)
		var m map[string]int
		m["x"] = 1
	}()
	<-done
	if failed == nil || !strings.Contains(failed.Error(), "nil map") {
		t.Fatal(failed)
	}
	var out strings.Builder
	GoroutinePanics.WriteMetrics(&out)
	if !strings.Contains(out.String(), `jighub_goroutine_panics_total{where="prueba"} 1`) {
		t.Error(out.String())
	}
}
