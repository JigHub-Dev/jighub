package blame

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"jighub/internal/highlight"
	"jighub/internal/store"
)

// cacheQ es la tabla blame_cache en una fila.
type cacheQ struct {
	store.Querier
	row store.BlameCache
}

func (q *cacheQ) GetBlame(context.Context, store.GetBlameParams) (store.BlameCache, error) {
	return q.row, nil
}

func (q *cacheQ) PutBlame(_ context.Context, a store.PutBlameParams) error {
	q.row = store.BlameCache{NLines: a.NLines, Runs: a.Runs}
	return nil
}

// Lo guardado antes de ajustar a las líneas de la vista se vuelve a calcular; lo nuevo vale.
func TestCachedIgnoresRunsWithoutVersion(t *testing.T) {
	q := &cacheQ{row: store.BlameCache{NLines: 1, Runs: []byte(`[{"s":1,"n":1,"tx":2}]`)}}
	svc, ctx := &Service{Q: q}, context.Background()
	if _, ok, err := svc.Cached(ctx, store.Project{}, "a", 2); ok || err != nil {
		t.Fatalf("lo de antes: ok=%v err=%v", ok, err)
	}
	if err := svc.save(ctx, store.Project{}, "a", Result{Tx: 2, LineTx: []uint64{2, 2, 1}}); err != nil {
		t.Fatal(err)
	}
	res, ok, err := svc.Cached(ctx, store.Project{}, "a", 2)
	if !ok || err != nil || !reflect.DeepEqual(res.LineTx, []uint64{2, 2, 1}) {
		t.Fatalf("lo nuevo: %+v ok=%v err=%v", res, ok, err)
	}
}

func TestRunsRoundTrip(t *testing.T) {
	in := []uint64{3, 3, 3, 7, 7, 3, 9}
	r := Runs(in)
	if len(r) != 4 || r[0] != (Run{1, 3, 3}) || r[3] != (Run{7, 1, 9}) {
		t.Fatalf("tramos = %+v", r)
	}
	if !reflect.DeepEqual(Expand(r, len(in)), in) {
		t.Fatal("Expand no devuelve lo mismo")
	}
}

// La autoría ajustada tiene siempre tantas líneas como pinta la vista, también con "\r" sueltos.
func TestRealignMatchesViewLines(t *testing.T) {
	for _, src := range []string{"a\nb\n", "a\r\nb", "a\rb\nc\n", "a\r\r\nb\n", "a\rb\rc\r", "a\n\r", "a\r\r", "\r\n\r\n"} {
		n := strings.Count(src, "\n") // las líneas de jig: parte solo en "\n"
		if !strings.HasSuffix(src, "\n") {
			n++
		}
		got := Realign(make([]uint64, n), []byte(src))
		if want := len(strings.Split(highlight.Normalize([]byte(src)), "\n")); len(got) != want {
			t.Errorf("%q: %d líneas de autoría, la vista pinta %d", src, len(got), want)
		}
	}
}
