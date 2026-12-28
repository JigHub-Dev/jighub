package web_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/jpeg"
	"image/png"
	"strings"
	"sync"
	"testing"

	"jighub/internal/store"
)

const crudoUno = "/equipo/jig/crudo/@1/"

func pngDe(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// jpegTumbado es un JPEG guardado de w×h cuyo EXIF pide girarlo un cuarto (orientación 6).
func jpegTumbado(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, h)), nil); err != nil {
		t.Fatal(err)
	}
	exif := []byte("Exif\x00\x00MM\x00\x2a\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00\x06\x00\x00\x00\x00\x00\x00")
	seg := binary.BigEndian.AppendUint16([]byte{0xff, 0xe1}, uint16(len(exif)+2))
	return append(append(append([]byte{0xff, 0xd8}, seg...), exif...), b.Bytes()[2:]...)
}

// webpDe es la cabecera de un WebP extendido de w×h: lo único que hace falta para medirlo.
func webpDe(w, h int) []byte {
	b := []byte("RIFF\x16\x00\x00\x00WEBPVP8X\x0a\x00\x00\x00\x00\x00\x00\x00")
	for _, n := range []int{w - 1, h - 1} {
		b = append(b, byte(n), byte(n>>8), byte(n>>16))
	}
	return b
}

func imagenesEnv(t *testing.T, readme string) (*env, store.Project) {
	t.Helper()
	e := newVisoresEnv(t, map[string][]byte{
		"README.md": []byte(readme),
		"img/a.png": pngDe(t, 400, 200), "img/b.png": pngDe(t, 400, 200), "img/movil.png": pngDe(t, 200, 300),
		"img/alta.png": pngDe(t, 300, 600), "img/chica.png": pngDe(t, 16, 16), "img/f.webp": webpDe(800, 400),
		"img/girada.jpg": jpegTumbado(t, 100, 60), "img/rota.png": []byte("esto no es una imagen"),
		"img/sin.svg":   []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 300 150"></svg>`),
		"img/con.svg":   []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="300" height="150px"></svg>`),
		"img/medio.svg": []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="300" height="150"><g>`),
	})
	ctx := context.Background()
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	return e, p
}

func TestImagenesDelReadmeConSusMedidas(t *testing.T) {
	e, p := imagenesEnv(t, "# Hola\n")
	img := func(src, rest string) string {
		if !strings.Contains(src, "//") && !strings.HasPrefix(src, "/") {
			src = crudoUno + src
		}
		return `<img src="` + src + `" alt="x"` + rest + `/>`
	}
	// igual: queda byte a byte como la pintó md.
	const igual = "="
	for _, c := range []struct{ name, src, given, want string }{
		{"sin medidas", "img/a.png", "", ` width="400" height="200"`},
		{"webp", "img/f.webp", "", ` width="800" height="400"`},
		{"foto girada por EXIF", "img/girada.jpg", "", ` width="60" height="100"`},
		{"svg con medidas", "img/con.svg", "", ` width="300" height="150"`},
		{"las dos del autor", "img/a.png", ` width="10" height="11"`, igual},
		{"solo el alto del autor", "img/a.png", ` height="20"`, igual},
		{"solo el ancho del autor", "img/a.png", ` width="100"`, ` width="100" height="50"`},
		{"ancho en porcentaje", "img/a.png", ` width="100%"`, ` width="400" height="200" class="md-ancho-100"`},
		{"porcentaje sin clase", "img/a.png", ` width="37%"`, igual},
		{"de fuera", "https://otro.example/img/a.png", "", igual},
		{"por el proxy", "/img?u=x", "", igual},
		{"rota", "img/rota.png", "", igual},
		{"no está", "img/falta.png", "", igual},
		{"svg solo con viewBox", "img/sin.svg", "", igual},
		{"svg mal formado", "img/medio.svg", "", igual},
		{"diminuta: ya le guarda sitio la hoja", "img/chica.png", "", igual},
		{"fuera del proyecto", "%2e%2e/a.png", "", igual},
	} {
		want := c.want
		if want == igual {
			want = c.given
		}
		got, complete := e.srv.SizeImagesForTest(context.Background(), p, 1, strings.TrimSuffix(crudoUno, "/"), "<p>"+img(c.src, c.given)+"</p>")
		if w := "<p>" + img(c.src, want) + "</p>"; got != w || !complete {
			t.Errorf("%s (completo %v):\n  sale     %s\n  esperaba %s", c.name, complete, got, w)
		}
	}
	for _, c := range []struct{ name, doc, want string }{
		{"portada jh-hero: el alto, a su tope", `<div class="jh-hero"><p>` + img("img/alta.png", "") + `</p></div>`,
			`<div class="jh-hero"><p>` + img("img/alta.png", ` width="56" height="112"`) + `</p></div>`},
		{"icono de un botón: se queda como estaba", `<div class="jh-buttons"><p>` + img("img/a.png", "") + `</p></div>`, ""},
		{"picture con variantes iguales", `<picture><source media="(prefers-color-scheme: dark)" srcset="` + crudoUno + `img/b.png"/>` + img("img/a.png", "") + `</picture>`,
			`<picture><source media="(prefers-color-scheme: dark)" srcset="` + crudoUno + `img/b.png"/>` + img("img/a.png", ` width="400" height="200"`) + `</picture>`},
		{"picture con otra forma en el móvil", `<picture><source media="(max-width: 600px)" srcset="` + crudoUno + `img/movil.png"/>` + img("img/a.png", "") + `</picture>`, ""},
	} {
		if c.want == "" {
			c.want = c.doc
		}
		if got, _ := e.srv.SizeImagesForTest(context.Background(), p, 1, strings.TrimSuffix(crudoUno, "/"), c.doc); got != c.want {
			t.Errorf("%s:\n  sale     %s\n  esperaba %s", c.name, got, c.want)
		}
	}
}

func TestImagenesDelReadmeLasDeArribaSinLazy(t *testing.T) {
	e, p := imagenesEnv(t, "# Hola\n")
	const lazy = ` loading="lazy"`
	one := `<img src="https://otro.example/a.png" alt=""` + lazy + `>`
	doc := "<h2>Título</h2>\n<p><a href=\"x\">" + one + "</a> " + one + "</p>\n<p>texto</p>\n<p>" + one + "</p>\n" + one
	got, _ := e.srv.SizeImagesForTest(context.Background(), p, 1, strings.TrimSuffix(crudoUno, "/"), doc)
	parts := strings.Split(got, "<p>texto</p>")
	if len(parts) != 2 || strings.Contains(parts[0], lazy) || strings.Count(parts[1], lazy) != 2 {
		t.Errorf("las del primer bloque van sin lazy y las demás con él:\n%s", got)
	}
}

// La portada y la página del archivo pintan cada una su README: la imagen se mide una sola vez, por su contenido.
func TestImagenesDelReadmeSeLeenUnaVez(t *testing.T) {
	var mu sync.Mutex
	reads := map[string]int{}
	onVisorInline = func(path string, length int) {
		if length == 512<<10 { // la cabecera de una imagen; el README entero se pide con un byte más
			mu.Lock()
			reads[path]++
			mu.Unlock()
		}
	}
	t.Cleanup(func() { onVisorInline = nil })
	e, _ := imagenesEnv(t, "![a](img/a.png)\n\ntexto\n\n![b](img/b.png)\n")
	for _, path := range []string{"/equipo/jig/", "/equipo/jig/archivo/@1/README.md", "/equipo/jig/archivo/@1/README.md"} {
		b := expect(t, e.get(t, path), 200, `src="`+crudoUno+`img/a.png"`)
		tag := func(file string) string {
			at := strings.Index(b, `<img src="`+crudoUno+file+`"`)
			if at < 0 {
				t.Fatalf("%s: falta %s", path, file)
			}
			return b[at : at+strings.IndexByte(b[at:], '>')+1]
		}
		if a := tag("img/a.png"); !strings.Contains(a, `width="400" height="200"`) || strings.Contains(a, "lazy") {
			t.Errorf("%s, la primera: %s", path, a)
		}
		if second := tag("img/b.png"); !strings.Contains(second, `width="400" height="200"`) || !strings.Contains(second, `loading="lazy"`) {
			t.Errorf("%s, la de abajo: %s", path, second)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if reads["img/a.png"] != 1 || reads["img/b.png"] != 1 {
		t.Errorf("cada imagen se mide una vez: %v", reads)
	}
}
