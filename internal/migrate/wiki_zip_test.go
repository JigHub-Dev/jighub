package migrate

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"slices"
	"testing"

	"jighub/internal/wiki"
)

func wikiZipOf(t *testing.T, comment string, entries ...[2]string) *bytes.Reader {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	if err := zw.SetComment(comment); err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		f, err := zw.Create(e[0])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write([]byte(e[1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return bytes.NewReader(buf.Bytes())
}

func TestZipDeUnaWiki(t *testing.T) {
	z := wikiZipOf(t, "", [2]string{"repo.wiki/Primeros-Pasos.md", "![x](img/a.png)"}, [2]string{"repo.wiki/guias/Instalar.md", "cómo"},
		[2]string{"repo.wiki/_Sidebar.md", "[[Primeros Pasos]]"}, [2]string{"repo.wiki/img/a.png", "x"},
		[2]string{"repo.wiki/.git/config", "no"}, [2]string{"repo.wiki/notas.rst", "no"}, [2]string{"repo.wiki/vacia.md", " "})
	a, err := readWikiArchive(z, z.Size())
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, p := range a.pages {
		titles = append(titles, p.Title)
	}
	if want := []string{"Primeros Pasos", "Sidebar", "guias / Instalar"}; !slices.Equal(titles, want) {
		t.Errorf("títulos: %q", titles)
	}
	if len(a.out.Skipped) != 1 || !slices.Equal(a.out.Left, []string{"repo.wiki/notas.rst"}) {
		t.Errorf("fuera: %v %q", a.out.Skipped, a.out.Left)
	}
	got, err := a.showImages(context.Background(), "Primeros-Pasos", a.pages[0].Body, func(name string) (string, error) { return "-/imagen/1", nil })
	if err != nil || got != "![x](-/imagen/1)" {
		t.Errorf("imagen: %q %v", got, err)
	}
	if a.image("Primeros-Pasos", "../../etc/passwd") != "" || a.image("Primeros-Pasos", "https://x/img/a.png") != "" {
		t.Error("una imagen de fuera del zip")
	}
}

func TestZipQueSeSaleDeSuSitio(t *testing.T) {
	for _, name := range []string{"../a.md", "/a.md", "a/../../b.md", `a\b.md`, "C:/a.md", "./a.md"} {
		z := wikiZipOf(t, "", [2]string{"bien.md", "x"}, [2]string{name, "x"})
		var we *wiki.Error
		if _, err := readWikiArchive(z, z.Size()); !errors.As(err, &we) {
			t.Errorf("%q entró: %v", name, err)
		}
	}
	basura := bytes.NewReader([]byte("esto no es un zip, ni de lejos"))
	if _, err := readWikiArchive(basura, basura.Size()); err == nil {
		t.Error("entró algo que no es un zip")
	}
}
