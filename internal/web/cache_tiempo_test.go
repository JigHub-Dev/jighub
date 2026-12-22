package web

import (
	"testing"
	"time"

	"jighub/internal/highlight"
)

// Lo que salió sin color por tiempo se guarda una hora y no lo que dura lo inmutable.
func TestMemoLoQueFaltoPorTiempo(t *testing.T) {
	c := newCache(10)
	for key, slow := range map[string]bool{"lento": true, "entero": false} {
		if _, err := memo(c, key, forever, func() (highlight.Result, error) { return highlight.Result{Slow: slow}, nil }); err != nil {
			t.Fatal(err)
		}
		if long := c.m[key].exp.After(time.Now().Add(highlight.SlowKept)); long == slow {
			t.Errorf("%s: vence %v", key, c.m[key].exp)
		}
	}
}
