package notify

import (
	"errors"
	"testing"
	"time"
)

func TestFallosSeguidosDelCorreo(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	m := &Mailer{Now: func() time.Time { return now }}
	want := func(n int, since time.Time) {
		t.Helper()
		if got, desde := m.Failing(); got != n || !desde.Equal(since) {
			t.Fatalf("fallos %d desde %v; quería %d desde %v", got, desde, n, since)
		}
	}
	m.anotarSalida(errors.New("sin conexión"))
	first := now
	now = now.Add(time.Minute)
	m.anotarSalida(errors.New("sin conexión"))
	want(2, first)
	m.anotarSalida(ErrRechazada) // el servidor contestó: ni suma ni pone a cero
	want(2, first)
	m.anotarSalida(nil)
	want(0, time.Time{})
}
