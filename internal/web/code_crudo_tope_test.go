package web

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/tope"
)

func visita(t *testing.T, ip string) context.Context {
	ctx, cancel := context.WithTimeout(tope.WithOrigin(authz.WithActor(context.Background(), authz.Anonymous), ip), 100*time.Millisecond)
	t.Cleanup(cancel)
	return ctx
}

func TestCrudoGrandeSinCuentaTieneTopePorDireccion(t *testing.T) {
	var held []func()
	t.Cleanup(func() {
		for _, free := range held {
			free()
		}
	})
	take := func(ctx context.Context, size int64) error {
		free, err := rawSlot(ctx, size)
		if err == nil {
			held = append(held, free)
		}
		return err
	}
	for range rawAnonEach {
		if err := take(visita(t, "2001:db8:1:2::1"), rawBig+1); err != nil {
			t.Fatal(err)
		}
	}
	// Otra dirección del mismo /64 es la misma línea de internet.
	if err := take(visita(t, "2001:db8:1:2::ffff"), rawBig+1); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("de más: %v", err)
	}
	signed := authz.WithActor(context.Background(), func() authz.Actor { return authz.Actor{ID: uuid.New()} })
	for name, ctx := range map[string]context.Context{"otra dirección": visita(t, "203.0.113.4"), "con cuenta": signed} {
		if err := take(ctx, rawBig+1); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := take(visita(t, "2001:db8:1:2::1"), rawBig); err != nil {
		t.Errorf("uno pequeño no pide hueco: %v", err)
	}
	held[0]()
	if err := take(visita(t, "2001:db8:1:2::1"), rawBig+1); err != nil {
		t.Errorf("tras soltar uno: %v", err)
	}
}

// Lo que no lleva el archivo no toma hueco: un HEAD, o quien ya lo tiene.
func TestCrudoSinCuerpo(t *testing.T) {
	for _, c := range []struct {
		method, inm  string
		tagged, want bool
	}{
		{http.MethodGet, "", true, false},
		{http.MethodHead, "", false, true},
		{http.MethodGet, `"abc"`, true, true},
		{http.MethodGet, `W/"abc"`, true, true},
		{http.MethodGet, `"otro"`, true, false},
		{http.MethodGet, `"abc"`, false, false}, // sin ETag en la respuesta no hay 304: llevaría el archivo entero
	} {
		r := httptest.NewRequest(c.method, "/", nil)
		r.Header.Set("If-None-Match", c.inm)
		if got := bodyless(r, "abc", c.tagged); got != c.want {
			t.Errorf("%s %q tagged=%v: %v", c.method, c.inm, c.tagged, got)
		}
	}
}

// Un pánico al abrir no se queda ni con la memoria ni con el hueco.
func TestCrudoConPanicoAlAbrirSueltaTodo(t *testing.T) {
	s := &Server{cache: newCache(8)} // sin jd: OpenContent entra en pánico
	p := store.Project{JigdProject: "p"}
	ctx := visita(t, "198.51.100.9")
	if _, err := memo(s.cache, "cat:"+scopeKey(ctx, p)+":1:big.bin", forever, func() (jigd.CatInfo, error) {
		return jigd.CatInfo{Size: 5 << 20}, nil
	}); err != nil {
		t.Fatal(err)
	}
	for range rawAnonEach + 1 {
		func() {
			defer func() {
				if recover() == nil {
					t.Fatal("tenía que entrar en pánico: la vez anterior no soltó el hueco")
				}
			}()
			_, _, _, _ = s.openRaw(ctx, httptest.NewRequest(http.MethodGet, "/", nil), p, 1, "big.bin", true)
		}()
	}
	other := authz.WithActor(context.Background(), func() authz.Actor { return authz.Actor{ID: uuid.New()} })
	_, release, err := tope.Heavy.TryReserve(other, tope.Heavy.Max())
	if err != nil {
		t.Fatalf("quedó memoria apartada: %v", err)
	}
	release()
}
