package migrate_test

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/png"
	"strings"
	"testing"
	"unicode"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/migrate"
	"jighub/internal/onboarding"
	"jighub/internal/wiki"
)

type fakeWiki []onboarding.WikiFile

func (f fakeWiki) FetchWiki(context.Context, string, string) (*onboarding.Wiki, error) {
	return &onboarding.Wiki{Files: f, Read: func(_ context.Context, i int) ([]byte, error) { return f[i].Body, nil }, Close: func() {}}, nil
}

func pngOf(side int) []byte {
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, side, side))); err != nil {
		panic(err)
	}
	return b.Bytes()
}

func (e *env) importWiki(files fakeWiki) string {
	e.t.Helper()
	e.svc.Wiki = wiki.New(e.q, conv.New(e.pool, e.q), authz.New(e.q), community.New(e.pool, e.q))
	e.svc.WikiSource = files
	m := e.start(e.existing(migrate.PieceWiki))
	e.run(m.ID)
	return e.step(m.ID, migrate.PieceWiki).Detail
}

// Lo que no es una página de Markdown no entra, y el resumen lo dice: cuántos y cuáles, con tope y sin lo que venga escondido
// en el nombre.
func TestWikiSaysWhatItLeftOut(t *testing.T) {
	e := newEnv(t)
	files := fakeWiki{
		{Path: "Home.md", Size: 6, Body: []byte("# Hola")},
		{Path: "img/diagrama.png", Size: 10},
		{Path: "Manual.rst", Size: 10},
		{Path: "_Sidebar.rst", Size: 1},
		{Path: "mala\x1b[31m\u202egnp.\nexe", Size: 1},
		{Path: strings.Repeat("a", 300) + ".png", Size: 1},
	}
	for i := range 25 {
		files = append(files, onboarding.WikiFile{Path: fmt.Sprintf("foto-%02d.jpg", i), Size: 1})
	}
	detail := e.importWiki(files)
	for _, want := range []string{"Quedaron fuera 30 archivos", "«img/diagrama.png»", "«Manual.rst»", "«_Sidebar.rst»", " y 10 más", "1 nuevo"} {
		if !strings.Contains(detail, want) {
			t.Errorf("el resumen no dice %q: %s", want, detail)
		}
	}
	for _, c := range detail {
		if !unicode.IsPrint(c) {
			t.Errorf("quedó el carácter %U: %q", c, detail)
		}
	}
	if strings.Contains(detail, strings.Repeat("a", 80)) || strings.Contains(detail, "foto-24") {
		t.Errorf("nombres sin acotar: %s", detail)
	}
}

func TestWikiWithOnlyImagesSaysSo(t *testing.T) {
	e := newEnv(t)
	detail := e.importWiki(fakeWiki{{Path: "logo.svg", Size: 1}})
	if !strings.Contains(detail, "Quedó fuera 1 archivo") || !strings.Contains(detail, "«logo.svg»") {
		t.Errorf("resumen: %s", detail)
	}
}

// Entran las imágenes de la propia wiki que alguna página muestra, sea como sea que la nombre; lo de fuera no se pide, lo que
// sale de la carpeta no es de la wiki, el código no se toca y los enlaces quedan como los escribe jighub. Repetir no duplica.
func TestWikiBringsItsImagesAndLinks(t *testing.T) {
	e := newEnv(t)
	home := strings.Join([]string{
		"![logo](images/logo.png)",
		`<img src="images/foto.png" alt="Foto" width="300">`,
		"[[images/logo.png|alt=Otra vez]]",
		"![por su dirección](https://github.com/acme/app/wiki/images/logo.png)",
		"![fuera](https://example.com/a.png)",
		"![sale](../secreto.png)",
		"![d](images/dibujo.svg) ![r](images/rota.png)",
		"[[cómo instalar|Primeros Pasos]]",
		"```\n[[texto|Primeros Pasos]] ![x](images/logo.png)\n```",
		"`[[a|b]]`",
	}, "\n\n")
	files := fakeWiki{
		{Path: "Home.md", Body: []byte(home)},
		{Path: "Primeros-Pasos.md", Body: []byte("Paso uno")},
		{Path: "images/logo.png", Body: pngOf(3)},
		{Path: "images/foto.png", Body: pngOf(5)},
		{Path: "images/dibujo.svg", Body: []byte("<svg/>")},
		{Path: "images/rota.png", Body: []byte("esto no es un PNG")},
		{Path: "secreto.png", Body: pngOf(7)},
	}
	for i := range files {
		files[i].Size = int64(len(files[i].Body))
	}
	detail := e.importWiki(files)
	for _, want := range []string{"Se trajeron 2 imágenes", "Quedaron fuera 3 archivos", "«images/dibujo.svg»", "«images/rota.png»", "«secreto.png»"} {
		if !strings.Contains(detail, want) {
			t.Errorf("el resumen no dice %q: %s", want, detail)
		}
	}
	who := wiki.Who{User: e.admin, Actor: authz.ActorOf(e.admin)}
	page, _, err := e.svc.Wiki.Get(e.ctx, e.proj, who, "home")
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(page.Body, "](-/imagen/"); n != 4 {
		t.Errorf("imágenes enlazadas: %d\n%s", n, page.Body)
	}
	for _, want := range []string{"![Foto](-/imagen/", "![Otra vez](-/imagen/", "](https://example.com/a.png)", "](../secreto.png)",
		"](images/dibujo.svg)", "[[Primeros Pasos|cómo instalar]]", "[[texto|Primeros Pasos]] ![x](images/logo.png)", "`[[a|b]]`"} {
		if !strings.Contains(page.Body, want) {
			t.Errorf("falta %q en:\n%s", want, page.Body)
		}
	}
	e.importWiki(files)
	images, err := e.q.ListWikiImages(e.ctx, e.proj.ID)
	if err != nil || len(images) != 2 {
		t.Fatalf("imágenes guardadas: %d, %v", len(images), err)
	}
}

// Los enlaces Markdown relativos entre páginas pasan a la dirección que jighub les da; las direcciones completas, lo que no
// es una página y el código se quedan como estaban.
func TestWikiRewritesRelativePageLinks(t *testing.T) {
	e := newEnv(t)
	home := strings.Join([]string{
		"[a](Otra-Pagina)", "[b](./Otra-Pagina.md#Una-Parte)", "[c](/acme/app/wiki/Otra-Pagina)",
		"[d](https://github.com/acme/app/wiki/Otra-Pagina)", "[e](No-Existe)", "[f](#aqui)", "[g](../Otra-Pagina)",
		"[h][ref]", "[ref]: Otra-Pagina", "`[x](Otra-Pagina)`", "```\n[y](Otra-Pagina)\n```",
	}, "\n\n")
	files := fakeWiki{{Path: "Home.md", Body: []byte(home)}, {Path: "Otra-Pagina.md", Body: []byte("texto")}}
	for i := range files {
		files[i].Size = int64(len(files[i].Body))
	}
	e.importWiki(files)
	who := wiki.Who{User: e.admin, Actor: authz.ActorOf(e.admin)}
	page, _, err := e.svc.Wiki.Get(e.ctx, e.proj, who, "home")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"[a](otra-pagina)", "[b](otra-pagina#una-parte)", "[c](otra-pagina)",
		"[d](https://github.com/acme/app/wiki/Otra-Pagina)", "[e](No-Existe)", "[f](#aqui)", "[g](../Otra-Pagina)",
		"[ref]: otra-pagina", "`[x](Otra-Pagina)`", "[y](Otra-Pagina)"} {
		if !strings.Contains(page.Body, want) {
			t.Errorf("falta %q en:\n%s", want, page.Body)
		}
	}
}
