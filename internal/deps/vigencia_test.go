package deps

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/deps/osv"
	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/store"
)

type unSoloGoMod string

func (m unSoloGoMod) ReadFile(context.Context, string, uint64, string, int64) ([]byte, jigd.CatInfo, error) {
	return []byte(m), jigd.CatInfo{}, nil
}

// zipDeFallos es la descarga de Go con un fallo (arreglado en 1.2.0) por cada paquete.
func zipDeFallos(t *testing.T, packages ...string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for i, name := range packages {
		f, err := w.Create(fmt.Sprintf("%d.json", i))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fmt.Fprintf(f, `{"id": "GO-%s", "modified": "2026-05-01T00:00:00Z", "summary": "fallo", "affected": [{"package": {"ecosystem": "Go",
			"name": %q}, "ranges": [{"type": "SEMVER", "events": [{"introduced": "0"}, {"fixed": "1.2.0"}]}]}]}`, name[len("example.com/"):], name); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// Una base que nadie usaba se queda con sus filas. Quien estrena su ecosistema no puede leer «sin fallos» en ellas: cuenta como
// sin revisar, se pide la descarga y al llegar se recalcula. Lo que sí encuentran los datos viejos se enseña.
func TestUnaBaseViejaNoDaNadaPorRevisado(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	q := store.New(pool)

	var mu sync.Mutex
	body := zipDeFallos(t, "example.com/viejo")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		_, _ = w.Write(body)
	}))
	t.Cleanup(server.Close)
	syncer := osv.NewSyncer(pool, osv.Config{URL: server.URL, Dir: t.TempDir()})
	if err := syncer.Sync(ctx, osv.Go); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE osv_sync SET synced_at = now() - interval '3 days'`); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	body = zipDeFallos(t, "example.com/viejo", "example.com/nuevo") // lo publicado desde entonces
	mu.Unlock()

	var org uuid.UUID
	if err := pool.QueryRow(ctx, `INSERT INTO organizations (slug, name) VALUES ('organizacion', 'O') RETURNING id`).Scan(&org); err != nil {
		t.Fatal(err)
	}
	p := store.Project{OrgID: org, Slug: "p", JigdProject: "p"}
	if err := pool.QueryRow(ctx, `INSERT INTO projects (org_id, slug, name, jigd_project) VALUES ($1, 'p', 'p', 'p') RETURNING id`, org).Scan(&p.ID); err != nil {
		t.Fatal(err)
	}
	if err := q.InsertPathTouches(ctx, store.InsertPathTouchesParams{ProjectID: p.ID, Tx: 1, Touches: []byte(`[{"path":"go.mod","op":"add","size":1}]`)}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO trunk_index_state (project_id, indexed_tip, touch_tip) VALUES ($1, 1, 1)`, p.ID); err != nil {
		t.Fatal(err)
	}

	var wanted []string
	mod := "module example.com/app\n\nrequire (\n\texample.com/viejo v1.0.0\n\texample.com/nuevo v1.0.0\n)\n"
	s := &Service{Q: q, Pool: pool, JD: unSoloGoMod(mod), Authz: authz.New(q), Hub: notify.New(q, nil, nil),
		Want: func(_ context.Context, ecosystems []string) { wanted = append(wanted, ecosystems...) }}

	look := func(missing []string, alerts ...string) {
		t.Helper()
		st, err := s.Status(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		computed, err := s.Computed(ctx, []uuid.UUID{p.ID})
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(st.Missing, missing) || computed[p.ID] != (len(missing) == 0) {
			t.Errorf("sin revisar %v (quiero %v), revisado %v", st.Missing, missing, computed[p.ID])
		}
		list, err := s.Alerts(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, a := range list {
			if a.State() == Open {
				got = append(got, a.Name)
			}
		}
		slices.Sort(got)
		if !slices.Equal(got, alerts) {
			t.Errorf("avisos abiertos %v, quiero %v", got, alerts)
		}
	}
	review := func(noBase []string) {
		t.Helper()
		res, err := s.Review(ctx, []ReviewSide{{Path: "go.mod", After: []byte(mod)}}, true)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(res.NoBase, noBase) {
			t.Errorf("revisión: sin base %v, quiero %v", res.NoBase, noBase)
		}
	}

	for range 2 { // recalcular con la misma base no cierra lo que encontró
		if err := s.Compute(ctx, p); err != nil {
			t.Fatal(err)
		}
		look([]string{"Go"}, "example.com/viejo")
	}
	if !slices.Contains(wanted, osv.Go) {
		t.Errorf("no se pidió la descarga: %v", wanted)
	}
	wanted = nil
	review([]string{"Go"})
	if !slices.Equal(wanted, []string{"Go"}) {
		t.Errorf("la revisión pidió %v", wanted)
	}

	added, err := syncer.SyncStale(ctx, 23*time.Hour, []string{osv.Go})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(added, []string{osv.Go}) { // con esto el trabajo pide el repaso de dependencias sin esperar a la pasada
		t.Errorf("lo que estaba viejo y ya no: %v", added)
	}
	look([]string{"Go"}, "example.com/viejo") // llegó la base, pero el proyecto aún no se cruzó con ella
	mark, err := s.SyncMark(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if stale, err := q.ListDepsStale(ctx, store.ListDepsStaleParams{OsvSync: mark, Lim: 10}); err != nil || !slices.Contains(stale, p.ID) {
		t.Fatalf("el repaso no lo recoge: %v %v", stale, err)
	}
	wanted = nil
	if err := s.Compute(ctx, p); err != nil {
		t.Fatal(err)
	}
	look(nil, "example.com/nuevo", "example.com/viejo")
	review(nil)
	if len(wanted) != 0 {
		t.Errorf("con la base al día se pidió %v", wanted)
	}
}
