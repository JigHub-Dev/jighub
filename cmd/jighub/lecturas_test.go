package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/politica"
	"jighub/internal/secretbox"
	"jighub/internal/store"
)

func TestAdminLecturasSoloEnciendeOApaga(t *testing.T) {
	for _, args := range [][]string{nil, {"aplicar"}, {"encender", "ya"}, {"on"}} {
		err := adminLecturas(context.Background(), config.Config{}, nil, args, &strings.Builder{})
		if err == nil || err.Error() != usoLecturas {
			t.Errorf("%q: %v", args, err)
		}
	}
}

// La orden deja lo mismo que el botón de /admin: el ajuste y la misma acción en la auditoría, a nombre del sistema y diciendo
// que fue desde la terminal.
func TestPonerLecturasPorOrden(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	for _, on := range []bool{false, true} {
		var out strings.Builder
		if err := ponerLecturas(ctx, pool, nil, on, &out); err != nil {
			t.Fatal(err)
		}
		if got, err := politica.PublicReads(ctx, q); err != nil || got != on {
			t.Fatalf("el ajuste: %v %v, quería %v", got, err, on)
		}
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'instance.public_reads'
			AND resource_id = 'lecturas_publicas' AND actor_kind = 'system' AND actor_id IS NULL
			AND detail->>'via' = 'terminal' AND (detail->>'encendido')::boolean = $1`, on).Scan(&n); err != nil || n != 1 {
			t.Fatalf("auditoría (encendido=%v): %d %v", on, n, err)
		}
	}
	// Con el modo privado se niega, como el botón.
	if err := q.SetInstanceSetting(ctx, store.SetInstanceSettingParams{Key: politica.SettingPrivateMode, Value: "true"}); err != nil {
		t.Fatal(err)
	}
	if err := ponerLecturas(ctx, pool, nil, true, &strings.Builder{}); err == nil {
		t.Fatal("con modo privado se encendió")
	}
}

// Una orden suelta con jigd por la red firma sus tokens con las claves del servidor: sin ellas la petición ni salía.
func TestJigdDeOrdenPorRedFirma(t *testing.T) {
	pool := dbtest.Pool(t)
	var auth atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a := r.Header.Get("Authorization"); a != "" {
			auth.Store(a)
		}
		http.Error(w, "nada", http.StatusBadRequest)
	}))
	defer srv.Close()
	dir := t.TempDir()
	if _, err := secretbox.LoadMasterKey("", dir); err != nil { // la que ya creó el servidor
		t.Fatal(err)
	}
	jd, err := jigdDeOrden(config.Config{BaseURL: "https://jighub.test", JigdURL: srv.URL, JigdAudiences: []string{srv.URL},
		DataDir: dir}, pool)
	if err != nil {
		t.Fatal(err)
	}
	// La respuesta no importa: lo que se mira es que llegó con token.
	_ = jd.SetProjectPublic(context.Background(), "web", false)
	if a, _ := auth.Load().(string); !strings.HasPrefix(a, "DPoP ") {
		t.Fatalf("Authorization = %q", a)
	}
}
