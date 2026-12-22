package web

import (
	"strconv"
	"testing"
)

func TestFolderPage(t *testing.T) {
	entries := make([]Entry, 2*folderPageSize+5)
	for i := range entries {
		entries[i].Name = strconv.Itoa(i)
	}
	small, p := folderPage(entries[:folderPageSize], "3", "/a")
	if len(small) != folderPageSize || p != (FolderPage{}) {
		t.Fatalf("una carpeta que cabe no se pagina: %d %+v", len(small), p)
	}
	for _, c := range []struct {
		raw, first string
		n          int
		want       FolderPage
	}{
		{"", "0", 1000, FolderPage{From: 1, To: 1000, Total: 2005, Next: "/a?pagina=2"}},
		{"2", "1000", 1000, FolderPage{From: 1001, To: 2000, Total: 2005, Prev: "/a", Next: "/a?pagina=3"}},
		{"999999999999999999999", "2000", 5, FolderPage{From: 2001, To: 2005, Total: 2005, Prev: "/a?pagina=2"}},
		{"-4", "0", 1000, FolderPage{From: 1, To: 1000, Total: 2005, Next: "/a?pagina=2"}},
	} {
		got, p := folderPage(entries, c.raw, "/a")
		if len(got) != c.n || got[0].Name != c.first || p != c.want {
			t.Fatalf("pagina=%q: %d entradas desde %s, %+v", c.raw, len(got), got[0].Name, p)
		}
	}
}
