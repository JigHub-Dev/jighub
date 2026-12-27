package codesearch

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"jighub/internal/codesearch/fakejigd"
)

// Con `tree_files` la lista es la misma que carpeta por carpeta, sin pedirlas; y sin la llamada se sigue como antes.
func TestListaEnPaginas(t *testing.T) {
	files := map[string]string{"z.txt": "z\n", "a-b.txt": "1\n", "a/c.txt": "2\n", "a/d/e f.txt": "3\n", "a.txt": "4\n"}
	for i := range 20 {
		files[fmt.Sprintf("m/%02d/x.go", i)] = fmt.Sprint(i)
	}
	later := map[string]string{}
	for p, c := range files {
		later[p] = c
	}
	later["a/c.txt"] = "cambiado\n"
	walkIn := func(page int) (*Snapshot, *fakejigd.Server, error) {
		jd := fakejigd.New(t, fakejigd.Repo{Project: "p", ListPage: page,
			Versions: []fakejigd.Version{{Files: files}, {Files: later}}})
		snap, err := Walk(context.Background(), jd.Client, "p", 2, nil)
		return snap, jd, err
	}

	folders, jd, err := walkIn(0)
	if err != nil || len(folders.Files) != 25 || jd.Calls("tree") < 20 {
		t.Fatalf("carpeta por carpeta: %v, %d llamadas", err, jd.Calls("tree"))
	}
	paged, jd, err := walkIn(10)
	if err != nil || !reflect.DeepEqual(paged, folders) {
		t.Fatalf("por páginas: %v\n%+v\n%+v", err, paged, folders)
	}
	if jd.Calls("tree") != 0 || jd.Calls("tree_files") != 3 {
		t.Fatalf("llamadas: tree %d, tree_files %d", jd.Calls("tree"), jd.Calls("tree_files"))
	}

	// Lo que no cabe se corta sin traerlo entero.
	limits(t, 1<<20, 600)
	_, jd, err = walkIn(2)
	if !errors.Is(err, ErrListTooBig) || jd.Calls("tree_files") >= 13 {
		t.Fatalf("tope: %v tras %d páginas", err, jd.Calls("tree_files"))
	}
}
