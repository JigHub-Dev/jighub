package web

import (
	"slices"
	"testing"

	"jighub/internal/jigd"
)

// La página de un cambio cuenta los archivos como la pestaña Archivos: un renombre, una vez.
func TestConRenombresCuentaUnaVez(t *testing.T) {
	show := []jigd.Change{{Op: "add", Path: "b"}, {Op: "delete", Path: "a"}, {Op: "delete", Path: "borrado"}, {Op: "add", Path: "nuevo"}}
	d := jigd.Diff{Files: []jigd.FileDiff{{Op: "rename", Path: "b", OldPath: "a"}, {Op: "rename", Path: "nuevo", OldPath: "no-estaba"}}}
	got := jigd.ConRenombres(slices.Clone(show), d)
	want := []jigd.Change{{Op: "rename", Path: "b", OldPath: "a"}, {Op: "delete", Path: "borrado"}, {Op: "add", Path: "nuevo"}}
	if !slices.Equal(got, want) {
		t.Fatalf("got %+v", got)
	}
}
