package web

import (
	"strings"
	"testing"

	"jighub/internal/proposals"
)

func TestGestionRutas(t *testing.T) {
	for _, c := range []struct{ raw, orig, want string }{
		{"docs/b.md", "a.md", "docs/b.md"},
		{"viejo/", "docs/a.md", "viejo/a.md"},
		{"viejo/", "docs", "viejo/docs"},
	} {
		if got, err := gestionDest(c.raw, c.orig); err != nil || got != c.want {
			t.Errorf("gestionDest(%q, %q) = %q %v; quería %q", c.raw, c.orig, got, err, c.want)
		}
	}
	for _, raw := range []string{"", "/", "../x", "a//b", ".git/", "a/./b"} {
		if _, err := gestionDest(raw, "a.md"); err == nil {
			t.Errorf("gestionDest(%q) debería fallar", raw)
		}
	}
	if !dentroDe("Docs/x", "docs") || dentroDe("docs2/x", "docs") || dentroDe("docs", "docs") {
		t.Error("dentroDe")
	}
	for rel, want := range map[string]string{"docs/a.md": "docs/a-copia.md", ".env.example": ".env-copia.example", ".gitignore": ".gitignore-copia", "Makefile": "Makefile-copia"} {
		if got := copyName(rel, false); got != want {
			t.Errorf("copyName(%q): %q, quería %q", rel, got, want)
		}
	}
	if got := copyName("v1.2", true); got != "v1.2-copia" {
		t.Errorf("copyName de carpeta: %q", got)
	}
	if got := movedTo("docs/b/c.md", "docs", "guias"); got != "guias/b/c.md" {
		t.Errorf("movedTo: %q", got)
	}
	if got := gestionWhat("docs/a.md", "docs/b.md", false); got != "Renombrar docs/a.md a docs/b.md" {
		t.Errorf("gestionWhat: %q", got)
	}
	if got := gestionWhat("docs", "", true); got != "Eliminar la carpeta docs" {
		t.Errorf("gestionWhat: %q", got)
	}
}

func TestGestionTope(t *testing.T) {
	snap := func(n int, size int64) gestionSnap { return gestionSnap{Exists: true, Count: n, Size: size} }
	big := snap(1, proposals.MaxFileBytes+1)
	big.Files = []gestionFile{{Path: "g.bin", Size: big.Size}}
	for name, c := range map[string]struct {
		g            gestionSnap
		move, direct bool
		want         string
		copyIt       bool
	}{
		"borrar justo":           {snap(1000, 1), false, true, "", false},
		"duplicar justo":         {snap(1000, 1), true, true, "", true},
		"duplicar de más":        {snap(1001, 1), true, true, "duplican hasta 1000", true},
		"borrar de más":          {snap(1001, 1), false, true, "hasta 1000", false},
		"mover justo":            {snap(500, 3<<20), true, true, "", false},
		"mover de más":           {snap(501, 1), true, true, "hasta 500", false},
		"mover pesado":           {snap(1, 3<<20+1), true, true, "3 MiB", false},
		"borrar pesado":          {snap(1, 3<<20+1), false, true, "", false},
		"proponer mover de más":  {snap(101, 1), true, false, "hasta 100", false},
		"proponer borrar de más": {snap(201, 1), false, false, "hasta 200", false},
		"proponer pesado":        {big, false, false, "1 MiB", false},
		"enlace":                 {gestionSnap{Exists: true, Count: 1, Link: "l"}, false, true, "enlace simbólico", false},
	} {
		l := UploadLimits{Files: 1000, Bytes: 3 << 20, FileBytes: 3 << 20} // un jig sin `blob_put`
		if !c.direct {
			l = UploadLimits{Files: proposals.MaxFiles, Bytes: 3 << 20, FileBytes: proposals.MaxFileBytes}
		}
		got := gestionTope(c.g, "x", c.move, c.copyIt, c.direct, l)
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%s: %q, quería %q", name, got, c.want)
		}
	}
}

func TestGestionFormTope(t *testing.T) {
	huge := strings.Repeat(`"`, 8<<20)
	f := gestionForm{Stamp: huge, Orig: "a", Dest: "b", Motive: "m"}
	if !f.fits() || f.Stamp != "" {
		t.Errorf("una huella enorme se descarta: quedan %d bytes", len(f.Stamp))
	}
	for name, f := range map[string]gestionForm{"ruta": {Dest: huge}, "motivo": {Motive: huge}, "notas": {Notes: huge}} {
		if f.fits() {
			t.Errorf("%s enorme no debe volver a pintarse", name)
		}
	}
}
