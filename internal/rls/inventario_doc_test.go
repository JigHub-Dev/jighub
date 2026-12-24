package rls_test

import (
	"errors"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"jighub/internal/rls"
)

// docs/diseno/RLS-INVENTARIO.md cuenta las tablas en sus dos títulos y las lista en sus filas (una fila puede llevar varias): el
// número, las filas y las listas de inventory.go tienen que decir lo mismo.
func TestInventarioDocumentado(t *testing.T) {
	raw, err := os.ReadFile("../../docs/diseno/RLS-INVENTARIO.md")
	if errors.Is(err, fs.ErrNotExist) {
		t.Skip("este árbol no trae el documento del inventario")
	}
	if err != nil {
		t.Fatal(err)
	}
	name := regexp.MustCompile("`([a-z0-9_]+)`")
	for _, c := range []struct {
		title string
		want  []string
	}{{"Tablas de organización", rls.Scoped}, {"Tablas globales", rls.Global}} {
		head := regexp.MustCompile(`(?m)^## ` + c.title + ` \((\d+)\)$`).FindSubmatchIndex(raw)
		if head == nil {
			t.Fatalf("falta el apartado «%s (n)»", c.title)
		}
		said, _ := strconv.Atoi(string(raw[head[2]:head[3]]))
		section, _, _ := strings.Cut(string(raw[head[1]:]), "\n## ")
		var listed []string
		for _, line := range strings.Split(section, "\n") {
			if !strings.HasPrefix(line, "| `") {
				continue
			}
			for _, m := range name.FindAllStringSubmatch(strings.Split(line, "|")[1], -1) {
				listed = append(listed, m[1])
			}
		}
		if said != len(listed) {
			t.Errorf("%s: el título dice %d y las filas listan %d", c.title, said, len(listed))
		}
		want := slices.Clone(c.want)
		slices.Sort(want)
		slices.Sort(listed)
		for _, table := range want {
			if _, ok := slices.BinarySearch(listed, table); !ok {
				t.Errorf("%s: falta la fila de %s", c.title, table)
			}
		}
		for i, table := range listed {
			if _, ok := slices.BinarySearch(want, table); !ok {
				t.Errorf("%s: %s tiene fila y no está en inventory.go", c.title, table)
			}
			if i > 0 && listed[i-1] == table {
				t.Errorf("%s: %s tiene dos filas", c.title, table)
			}
		}
	}
}
