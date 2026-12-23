package proposals_test

import (
	"testing"

	"jighub/internal/proposals"
)

// Lo visto se desmarca solo cuando una versión cambia el archivo, y se queda cuando no lo toca.
func TestArchivosVistosSeDesmarcanSiElArchivoCambia(t *testing.T) {
	e := newRealEnv(t, map[string]string{"a.txt": "uno\n", "b.txt": "uno\n"}, nil)
	pr := e.propose("Dos archivos", map[string]string{"a.txt": "dos\n", "b.txt": "dos\n"})
	if err := e.svc.MarkViewed(e.ctx, e.p, pr, 0, e.carmen.ID, nil, true, true); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.MarkViewed(e.ctx, e.p, pr, 0, e.carmen.ID, []string{"no-esta.txt"}, false, true); err == nil {
		t.Fatal("marcar un archivo que no está debe fallar")
	}
	next, err := e.svc.AddRevision(e.ctx, e.p, e.ana, pr.Number, proposals.Input{Files: []proposals.FileInput{
		{Path: "a.txt", Content: []byte("tres\n")}, {Path: "b.txt", Content: []byte("dos\n")}}})
	if err != nil {
		t.Fatal(err)
	}
	files, version, err := e.svc.ViewedFiles(e.ctx, e.p, next, 0, e.carmen.ID)
	if err != nil || version != 2 {
		t.Fatal(version, err)
	}
	got := map[string]bool{}
	for _, f := range files {
		got[f.Path] = f.Viewed
	}
	if got["a.txt"] || !got["b.txt"] {
		t.Fatalf("visto: %v", got)
	}
	if other, _, err := e.svc.ViewedFiles(e.ctx, e.p, next, 0, e.ana.ID); err != nil || other[0].Viewed || other[1].Viewed {
		t.Fatalf("lo visto es de cada quien: %v %v", other, err)
	}
}
