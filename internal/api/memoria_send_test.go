package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"jighub/internal/tope"
)

type keptResponse struct {
	*httptest.ResponseRecorder
	release func()
}

func (k *keptResponse) Keep(release func()) { k.release = release }

// Armada la respuesta, de lo sumado con more solo sigue apartado lo que el búfer pasa de lo propio.
func TestLoSumadoSeEncogeAlSalir(t *testing.T) {
	total := tope.Heavy.Total()
	tope.Heavy.SetTotal(tope.MinTotal)
	t.Cleanup(func() { tope.Heavy.SetTotal(total) })
	before := tope.Heavy.Used()

	const own = 1 << 20
	r := httptest.NewRequest("GET", "/", nil)
	ctx, release, err := tope.Heavy.Reserve(context.Background(), own)
	if err != nil {
		t.Fatal(err)
	}
	k := &keptResponse{ResponseRecorder: httptest.NewRecorder()}
	b := &bufWriter{w: k, h: http.Header{}}
	hold(b, r, ctx, own, release)
	lent, ok := tope.Heavy.TryLend(64 << 20)
	if !ok {
		t.Fatal("sin sitio para sumar")
	}
	b.extra = append(b.extra, lent)
	_, _ = b.Write(make([]byte, 3*own))

	b.send(k, b.body.Bytes())
	if got := tope.Heavy.Used() - before; got != int64(b.body.Cap()) {
		t.Errorf("apartado %d, el búfer es %d", got, b.body.Cap())
	}
	k.release()
	if got := tope.Heavy.Used(); got != before {
		t.Errorf("al soltar queda %d (antes %d)", got, before)
	}
}
