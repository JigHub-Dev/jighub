package api_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/deps"
	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/store"
)

type porRuta map[uint64]map[string]string // contenido de cada ruta en cada @N; «enorme» es un archivo que no se deja leer

func (a porRuta) ReadFile(_ context.Context, _ string, tx uint64, path string, _ int64) ([]byte, jigd.CatInfo, error) {
	if a[tx][path] == "enorme" {
		return nil, jigd.CatInfo{}, &jigd.ContentTooLarge{}
	}
	return []byte(a[tx][path]), jigd.CatInfo{}, nil
}

// Un archivo que se rompe conserva sus paquetes, y esos cuentan para el tope: otro nuevo, aunque vaya antes, no los suma encima.
func TestDependenciasArchivoRotoCuentaEnElTope(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	mod := func(name string) string {
		var b strings.Builder
		b.WriteString("module acme/" + name + "\n\ngo 1.24\n\nrequire (\n")
		for i := range deps.MaxPackages {
			fmt.Fprintf(&b, "\texample.com/%s/p%d v1.0.0\n", name, i)
		}
		b.WriteString(")\n")
		return b.String()
	}
	files := porRuta{1: {"a/go.mod": mod("a")}, 2: {"a/go.mod": "enorme", "go.mod": mod("b")}}
	svc := &deps.Service{Q: f.q, Pool: f.pool, JD: files, Authz: authz.New(f.q), Hub: notify.New(f.q, nil, nil)}
	svc.Base = func(store.Querier) deps.Base { return fallos{} }
	f.a.SetTools(api.Tools{Deps: svc})

	tronco := func(tx int64, touches string) {
		t.Helper()
		if err := f.q.InsertPathTouches(ctx, store.InsertPathTouchesParams{ProjectID: f.priv.ID, Tx: tx, Touches: []byte(touches)}); err != nil {
			t.Fatal(err)
		}
		if _, err := f.pool.Exec(ctx, `INSERT INTO trunk_index_state (project_id, indexed_tip, touch_tip) VALUES ($1, $2, $2)
			ON CONFLICT (project_id) DO UPDATE SET indexed_tip = $2, touch_tip = $2`, f.priv.ID, tx); err != nil {
			t.Fatal(err)
		}
		if err := svc.Compute(ctx, f.priv); err != nil {
			t.Fatal(err)
		}
	}
	stored := func() (n int) {
		t.Helper()
		if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM deps_package WHERE project_id = $1`, f.priv.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	tronco(1, `[{"path":"a/go.mod","op":"add","size":1}]`)
	if n := stored(); n != deps.MaxPackages {
		t.Fatalf("paquetes al empezar: %d", n)
	}
	tronco(2, `[{"path":"a/go.mod","op":"modify","size":1},{"path":"go.mod","op":"add","size":1}]`)
	for range 2 {
		if n := stored(); n > deps.MaxPackages {
			t.Fatalf("paquetes guardados: %d, el tope es %d", n, deps.MaxPackages)
		}
		if err := svc.Compute(ctx, f.priv); err != nil {
			t.Fatal(err)
		}
	}
}
