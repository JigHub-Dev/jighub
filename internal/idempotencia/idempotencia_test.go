package idempotencia_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/dbtest"
	"jighub/internal/idempotencia"
)

// Estas pruebas necesitan JIGHUB_TEST_DATABASE_URL (sin él se saltan).

func TestStore(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	s := idempotencia.Store{DB: pool, Master: bytes.Repeat([]byte{1}, 32)}
	k := idempotencia.Posts
	ana, beto := uuid.New(), uuid.New()
	q, body := []byte("q"), []byte("b")

	claim, prior, err := s.Begin(ctx, k, "a", ana, q, nil, time.Minute)
	if err != nil || prior != nil {
		t.Fatalf("la primera abre: %+v %v", prior, err)
	}
	if _, prior, err := s.Begin(ctx, k, "a", ana, q, nil, time.Minute); err != nil || prior == nil || prior.Done {
		t.Fatalf("la segunda la ve en curso: %+v %v", prior, err)
	}
	if err := s.Release(ctx, "a", claim); err != nil {
		t.Fatal(err)
	}
	claim, prior, err = s.Begin(ctx, k, "a", ana, q, nil, time.Minute)
	if err != nil || prior != nil {
		t.Fatalf("lo soltado se puede repetir: %+v %v", prior, err)
	}
	if err := s.Finish(ctx, k, "a", claim, 201, http.Header{"Location": {"/x"}}, []byte("secreto-devuelto"), body); err != nil {
		t.Fatal(err)
	}
	if err := s.Release(ctx, "a", claim); err != nil { // no toca lo terminado
		t.Fatal(err)
	}
	_, prior, err = s.Begin(ctx, k, "a", ana, q, nil, time.Minute)
	if err != nil || prior == nil || !prior.Done || prior.Lost || prior.Status != 201 || string(prior.Response) != "secreto-devuelto" ||
		prior.Header.Get("Location") != "/x" || !bytes.Equal(prior.Body, body) || !bytes.Equal(prior.Query, q) {
		t.Fatalf("lo guardado: %+v %v", prior, err)
	}
	other := idempotencia.Store{DB: pool, Master: bytes.Repeat([]byte{2}, 32)}
	if _, prior, err := other.Begin(ctx, k, "a", ana, q, nil, time.Minute); err != nil || prior == nil || !prior.Lost || prior.Response != nil {
		t.Fatalf("con otra clave maestra no se abre: %+v %v", prior, err)
	}

	// Caducada, vale como nueva, y quien la tenía antes ya no escribe en ella.
	if _, err := pool.Exec(ctx, `UPDATE api_idempotency_keys SET expires_at = now() - interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	fresh, prior, err := s.Begin(ctx, k, "a", ana, q, nil, time.Minute)
	if err != nil || prior != nil || fresh == claim {
		t.Fatalf("caducada: %+v %v", prior, err)
	}
	if err := s.Finish(ctx, k, "a", claim, 200, nil, []byte("tarde"), body); err != nil {
		t.Fatal(err)
	}
	if _, prior, err := s.Begin(ctx, k, "a", ana, q, nil, time.Minute); err != nil || prior == nil || prior.Done {
		t.Fatalf("la petición vieja no escribe: %+v %v", prior, err)
	}

	big := make([]byte, idempotencia.MaxResponse+1)
	claim, _, err = s.Begin(ctx, k, "enorme", ana, q, nil, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Finish(ctx, k, "enorme", claim, 201, nil, big, body); err != nil {
		t.Fatal(err)
	}
	if _, prior, err := s.Begin(ctx, k, "enorme", ana, q, nil, time.Minute); err != nil || prior == nil || !prior.Lost {
		t.Fatalf("respuesta grande: %+v %v", prior, err)
	}

	// El cupo es por cuenta: llenar el de Ana olvida lo suyo más viejo, nunca lo de Beto.
	small := idempotencia.Kind{Name: "post", TTL: time.Minute, Entries: 3, Bytes: 1 << 20}
	for i, who := range []uuid.UUID{beto, ana, ana, ana, ana} {
		id := "cupo-" + strconv.Itoa(i)
		claim, prior, err := s.Begin(ctx, small, id, who, q, nil, time.Minute)
		if err != nil || prior != nil {
			t.Fatalf("%s: %+v %v", id, prior, err)
		}
		if err := s.Finish(ctx, small, id, claim, 201, nil, nil, body); err != nil {
			t.Fatal(err)
		}
	}
	count := func(where string, args ...any) (n int) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM api_idempotency_keys WHERE `+where, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count(`account = $1 AND status IS NOT NULL`, ana); n > 3 {
		t.Errorf("cupo de Ana: %d", n)
	}
	if count(`id = 'cupo-0'`) != 1 || count(`id = 'cupo-4'`) != 1 || count(`id = 'cupo-1'`) != 0 {
		t.Error("se olvidó lo que no era")
	}

	// Con todo en curso no se abre otra.
	busy := uuid.New()
	for i := range 3 {
		if _, _, err := s.Begin(ctx, small, "curso-"+strconv.Itoa(i), busy, q, nil, time.Minute); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := s.Begin(ctx, small, "curso-3", busy, q, nil, time.Minute); !errors.Is(err, idempotencia.ErrFull) {
		t.Fatalf("cupo en curso: %v", err)
	}

	if _, err := pool.Exec(ctx, `UPDATE api_idempotency_keys SET expires_at = now() - interval '1 second' WHERE account = $1`, busy); err != nil {
		t.Fatal(err)
	}
	if n, err := idempotencia.Purge(ctx, pool); err != nil || n != 3 {
		t.Fatalf("limpieza: %d %v", n, err)
	}
}
