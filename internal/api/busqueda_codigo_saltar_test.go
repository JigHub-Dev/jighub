package api_test

import (
	"context"
	"fmt"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/codesearch"
	"jighub/internal/codesearch/fakejigd"
)

// Con proyecto: salen 30 archivos y `skip` trae los demás.
func TestBusquedaDeCodigoSiguePorArchivos(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	files := map[string]string{}
	for i := range 35 {
		files[fmt.Sprintf("f%02d.txt", i)] = "aguja\n"
	}
	fj := fakejigd.New(t, fakejigd.Repo{Project: "abierto", Versions: []fakejigd.Version{{Agent: "ana", Motive: "crea", Task: "t1", Files: files}}})
	f.a.SetTools(api.Tools{JD: fj.Client, SearchDB: f.pool})
	snap, err := codesearch.Walk(ctx, fj.Client, f.pub.JigdProject, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (&codesearch.Indexer{DB: f.pool, Jigd: fj.Client}).Ensure(ctx, f.pub.ID, f.pub.JigdProject, snap); err != nil {
		t.Fatal(err)
	}
	if err := codesearch.SetState(ctx, f.pool, f.pub.ID, codesearch.State{Tx: 1, Files: len(snap.Files)}); err != nil {
		t.Fatal(err)
	}
	token := f.token(t, f.ana, f.ana, authz.ProjectRead)
	page := func(skip string) (paths []string, next, more float64) {
		code, obj, _ := f.send("GET", "/api/v1/search/code?q=aguja+proyecto:acme/abierto"+skip, token, "")
		if code != 200 {
			t.Fatalf("%q: %d %v", skip, code, obj)
		}
		p := obj["projects"].([]any)[0].(map[string]any)
		for _, x := range p["files"].([]any) {
			paths = append(paths, x.(map[string]any)["path"].(string))
		}
		next, _ = p["next_skip"].(float64)
		more, _ = p["more_files"].(float64)
		return paths, next, more
	}
	first, next, more := page("")
	if len(first) != 30 || first[0] != "f00.txt" || next != 30 || more != 5 {
		t.Fatalf("primera: %d %v %v %v", len(first), first, next, more)
	}
	rest, next, more := page("&skip=30")
	if len(rest) != 5 || rest[0] != "f30.txt" || next != 0 || more != 0 {
		t.Fatalf("resto: %v %v %v", rest, next, more)
	}
}
