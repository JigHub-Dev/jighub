package apiusage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
)

type fakeStore struct {
	writes int
	rows   []row
	// clients son las versiones de cliente volcadas (clientes_test.go).
	clients []clientRow
	err     error
}

func (f *fakeStore) RecordClientVersions(_ context.Context, raw []byte) error {
	if f.err != nil {
		return f.err
	}
	var rows []clientRow
	if err := json.Unmarshal(raw, &rows); err != nil {
		return err
	}
	f.clients = append(f.clients, rows...)
	return nil
}

func (f *fakeStore) AddApiUsage(_ context.Context, raw []byte) error {
	if f.err != nil {
		return f.err
	}
	f.writes++
	var rows []row
	if err := json.Unmarshal(raw, &rows); err != nil {
		return err
	}
	f.rows = append(f.rows, rows...)
	return nil
}

func recorder() (*Recorder, *fakeStore) {
	db := &fakeStore{}
	r := NewRecorder(db)
	r.SetClock(func() time.Time { return time.Date(2026, 12, 22, 23, 0, 0, 0, time.UTC) })
	return r, db
}

func marked(token, user uuid.UUID) *Mark {
	ctx, m := Marked(context.Background())
	Identify(ctx, KindToken, token, user)
	return m
}

func TestCuentaPorTandasYSepararErroresDeRechazos(t *testing.T) {
	r, db := recorder()
	token, user := uuid.New(), uuid.New()
	for _, status := range []int{200, 201, 304, 404, 500, 429, 429} {
		r.Done(marked(token, user), "GET /api/v1/user", status)
	}
	if db.writes != 0 {
		t.Fatalf("contar no escribe en la base: %d escrituras", db.writes)
	}
	if err := r.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := row{Day: "2026-12-22", Kind: KindToken, SubjectID: token, UserID: user, Route: "GET /api/v1/user", Requests: 7, Errors: 2, Limited: 2}
	if db.writes != 1 || len(db.rows) != 1 || db.rows[0] != want {
		t.Fatalf("volcado: %d %+v", db.writes, db.rows)
	}
	if err := r.Flush(context.Background()); err != nil || db.writes != 1 {
		t.Fatalf("sin nada pendiente no se escribe: %v %d", err, db.writes)
	}
}

func TestSinTokenNoCuentaYValeElPrimero(t *testing.T) {
	r, db := recorder()
	_, anon := Marked(context.Background())
	r.Done(anon, "GET /api/v1/projects", 200)
	ctx, m := Marked(context.Background())
	first, user := uuid.New(), uuid.New()
	Identify(ctx, KindToken, first, user)
	Identify(ctx, KindToken, uuid.New(), uuid.New())
	r.Done(m, "GET /api/v1/projects", 200)
	Identify(context.Background(), KindToken, first, user) // sin marca no hace nada
	if err := r.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(db.rows) != 1 || db.rows[0].SubjectID != first || db.rows[0].Requests != 1 {
		t.Fatalf("%+v", db.rows)
	}
}

func TestTopeDeRutasPorTitular(t *testing.T) {
	r, db := recorder()
	token, user := uuid.New(), uuid.New()
	for i := range maxRoutes + 20 {
		r.Done(marked(token, user), fmt.Sprintf("GET /api/v1/r%d", i), 200)
	}
	if err := r.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	var total, other int64
	for _, x := range db.rows {
		total += x.Requests
		if x.Route == RouteOther {
			other = x.Requests
		}
	}
	if len(db.rows) != maxRoutes || total != maxRoutes+20 || other != 21 {
		t.Fatalf("filas %d, peticiones %d, otras %d", len(db.rows), total, other)
	}
}

func TestLoQueNoSePudoEscribirVuelve(t *testing.T) {
	r, db := recorder()
	token, user := uuid.New(), uuid.New()
	r.Done(marked(token, user), "GET /api/v1/user", 200)
	db.err = errors.New("base caída")
	if err := r.Flush(context.Background()); err == nil {
		t.Fatal("quería el error")
	}
	r.Done(marked(token, user), "GET /api/v1/user", 500)
	db.err = nil
	if err := r.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(db.rows) != 1 || db.rows[0].Requests != 2 || db.rows[0].Errors != 1 {
		t.Fatalf("%+v", db.rows)
	}
}

func TestCountEnvuelveUnaRuta(t *testing.T) {
	r, db := recorder()
	token, user := uuid.New(), uuid.New()
	h := r.Count(RouteMCP, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Header.Get("Authorization") != "" {
			Identify(req.Context(), KindToken, token, user)
		}
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	for _, auth := range []string{"Bearer x", ""} {
		req := httptest.NewRequest("POST", "/mcp?q=secreto", nil)
		req.Header.Set("Authorization", auth)
		h.ServeHTTP(httptest.NewRecorder(), req)
	}
	if err := r.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(db.rows) != 1 || db.rows[0].Route != "POST /mcp" || db.rows[0].Limited != 1 || db.rows[0].Requests != 1 {
		t.Fatalf("%+v", db.rows)
	}
}

func TestSinContadorNoPasaNada(t *testing.T) {
	var r *Recorder
	r.Done(marked(uuid.New(), uuid.New()), RouteMCP, 200)
	if err := r.Flush(context.Background()); err != nil {
		t.Fatal(err)
	}
	next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	r.Count(RouteMCP, next).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/mcp", nil))
}

func TestVentana(t *testing.T) {
	now := time.Date(2026, 12, 22, 23, 59, 0, 0, time.UTC)
	if got := Since(now, 1).Format(time.DateOnly); got != "2026-12-22" {
		t.Errorf("hoy: %s", got)
	}
	if got := Since(now, 0).Format(time.DateOnly); got != "2026-11-23" {
		t.Errorf("30 días: %s", got)
	}
	if Days(-1) != MaxDays || Days(99) != MaxDays || Days(7) != 7 {
		t.Error("Days no ajusta")
	}
}
