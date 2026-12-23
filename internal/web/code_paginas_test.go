package web

import (
	"jighub/internal/web/vistas/vcodigo"
	"strconv"
	"testing"
)

func TestFolderPage(t *testing.T) {
	entries := make([]vcodigo.Entry, 2*folderPageSize+5)
	for i := range entries {
		entries[i].Name = strconv.Itoa(i)
	}
	small, p := folderPage(entries[:folderPageSize], "3", "/a")
	if len(small) != folderPageSize || p != (vcodigo.FolderPage{}) {
		t.Fatalf("una carpeta que cabe no se pagina: %d %+v", len(small), p)
	}
	for _, c := range []struct {
		Raw, first string
		N          int `json:"-"`
		want       vcodigo.FolderPage
	}{
		{"", "0", 1000, vcodigo.FolderPage{From: 1, To: 1000, Total: 2005, Next: "/a?pagina=2"}},
		{"2", "1000", 1000, vcodigo.FolderPage{From: 1001, To: 2000, Total: 2005, Prev: "/a", Next: "/a?pagina=3"}},
		{"999999999999999999999", "2000", 5, vcodigo.FolderPage{From: 2001, To: 2005, Total: 2005, Prev: "/a?pagina=2"}},
		{"-4", "0", 1000, vcodigo.FolderPage{From: 1, To: 1000, Total: 2005, Next: "/a?pagina=2"}},
	} {
		got, p := folderPage(entries, c.Raw, "/a")
		if len(got) != c.N || got[0].Name != c.first || p != c.want {
			t.Fatalf("pagina=%q: %d entradas desde %s, %+v", c.Raw, len(got), got[0].Name, p)
		}
	}
}
