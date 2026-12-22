package gallery_test

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"strings"
	"testing"
	"unicode/utf8"

	"jighub/internal/gallery"
)

func pngOf(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// repo es un repositorio de juguete: ruta -> contenido.
func repo(files map[string][]byte) func(string) ([]byte, error) {
	return func(name string) ([]byte, error) {
		if b, ok := files[name]; ok {
			return b, nil
		}
		return nil, errors.New("no existe " + name)
	}
}

func TestFromReadmeFrase(t *testing.T) {
	for name, c := range map[string]struct{ src, want string }{
		"título, insignias y párrafo": {"# Jig\n\n[![CI](https://img.shields.io/x.svg)](https://ci) [![cov](https://codecov.io/b.svg)](https://c)\n\n**jig** es un control de versiones para *enjambres* de agentes. Está escrito en Rust.\n",
			"jig es un control de versiones para enjambres de agentes."},
		"sin markdown ni enlaces": {"Una [biblioteca](https://x.dev) para `parsear` fechas :rocket: sin dependencias\n",
			"Una biblioteca para parsear fechas sin dependencias"},
		"menú de enlaces fuera": {"<p align=\"center\"><a href=\"a\">Documentación</a> · <a href=\"b\">Sitio web</a> · <a href=\"c\">Discusiones</a></p>\n\n<p align=\"center\">Compila proyectos grandes en segundos.</p>\n",
			"Compila proyectos grandes en segundos."},
		"HTML centrado":          {"<div align=\"center\">\n  <h1>Título</h1>\n  Guarda secretos fuera del repositorio.\n</div>\n", "Guarda secretos fuera del repositorio."},
		"cita como lema":         {"# x\n\n> Pruebas que corren solas. Sin configurar nada.\n", "Pruebas que corren solas."},
		"alerta no":              {"> [!WARNING]\n> Este proyecto cambia mucho todavía.\n\nUn servidor de colas pequeño.\n", "Un servidor de colas pequeño."},
		"abreviaturas":           {"Sirve para medir cosas, p. ej. latencias de red. Y más.\n", "Sirve para medir cosas, p. ej. latencias de red."},
		"entrada de datos":       {"---\ntitle: Algo que no es la frase\n---\n\nConvierte CSV en tablas SQL.\n", "Convierte CSV en tablas SQL."},
		"solo listas":            {"# Título\n\n- uno\n- dos\n\n```\ncódigo de ejemplo aquí\n```\n", ""},
		"solo insignias":         {"# T\n\n![a](https://img.shields.io/a) ![b](https://img.shields.io/b)\n", ""},
		"introducción de código": {"# T\n\nInstala con:\n\n    go install x\n", ""},
		"vacío":                  {"", ""},
	} {
		got, _, _ := gallery.FromReadme(context.Background(), "", []byte(c.src), nil)
		if got != c.want {
			t.Errorf("%s: %q, quiero %q", name, got, c.want)
		}
	}
}

func TestFromReadmeFraseLargaCortaEnPalabra(t *testing.T) {
	long := strings.Repeat("palabra ", 60) + "final."
	got, _, _ := gallery.FromReadme(context.Background(), "", []byte(long), nil)
	if n := utf8.RuneCountInString(got); n > 160 || n < 120 {
		t.Fatalf("%d caracteres: %q", n, got)
	}
	if !strings.HasSuffix(got, "palabra…") {
		t.Errorf("no cortó entre palabras: %q", got)
	}
}

func TestFromReadmeImagen(t *testing.T) {
	files := map[string][]byte{
		"docs/captura.png":   pngOf(t, 800, 500),
		"docs/pequeña.png":   pngOf(t, 64, 64),
		"assets/logo.png":    pngOf(t, 120, 40),
		"assets/icon.png":    pngOf(t, 512, 512),
		"assets/banner.svg":  []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1280 400"/>`),
		"assets/chapita.svg": []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="104" height="20"/>`),
		"assets/glifo.svg":   []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"/>`),
		"falsa.png":          []byte("esto no es una imagen"),
	}
	for name, c := range map[string]struct{ src, want string }{
		"salta insignias y va a la captura": {"[![CI](https://github.com/a/b/actions/workflows/ci.yml/badge.svg)](x) ![v](https://img.shields.io/v) ![c](docs/captura.png)", "docs/captura.png"},
		"ruta relativa con ./":              {"![c](./docs/captura.png?raw=true)", "docs/captura.png"},
		"ruta desde la raíz":                {"![c](/docs/captura.png)", "docs/captura.png"},
		"pequeñas, iconos y falsas fuera":   {"![a](docs/pequeña.png) ![b](assets/logo.png) ![c](assets/icon.png) ![d](falsa.png) ![e](docs/no-esta.png)", ""},
		"SVG de banner":                     {"![a](assets/chapita.svg) ![b](assets/glifo.svg) ![c](assets/banner.svg)", "assets/banner.svg"},
		"fuera del repositorio":             {"![a](../../etc/captura.png)", ""},
		"externa https":                     {`<img src="https://ejemplo.dev/pantalla.png">`, "https://ejemplo.dev/pantalla.png"},
		"http no":                           {"![a](http://ejemplo.dev/pantalla.png)", ""},
		"data no":                           {`<img src="data:image/png;base64,AAAA">`, ""},
		"externa diminuta":                  {`<img src="https://ejemplo.dev/x.png" width="32"> <img src="https://ejemplo.dev/logo.png">`, ""},
		"logo grande declarado":             {`<img src="https://ejemplo.dev/logo.png" width="400">`, "https://ejemplo.dev/logo.png"},
		"oscura no, clara sí":               {"![a](https://e.dev/o.png#gh-dark-mode-only) ![b](https://e.dev/c.png#gh-light-mode-only)", "https://e.dev/c.png#gh-light-mode-only"},
		"en un título":                      {"<h1 align=\"center\"><img src=\"docs/captura.png\" alt=\"x\"></h1>", "docs/captura.png"},
		"dentro de código no":               {"```\n<img src=\"docs/captura.png\">\n```\n", ""},
	} {
		_, got, _ := gallery.FromReadme(context.Background(), "", []byte(c.src), repo(files))
		if got != c.want {
			t.Errorf("%s: %q, quiero %q", name, got, c.want)
		}
	}
}

func TestImageSrc(t *testing.T) {
	proxy := func(u string) string { return "/img?u=" + u }
	for _, c := range []struct{ version, image, want string }{
		{"abc", "https://e.dev/x.png", "/a/b/portada?v=abc"},
		{"", "https://e.dev/x.png", "/img?u=https://e.dev/x.png"},
		{"", "docs/x.png", "/a/b/portada"},
		{"", "", ""},
	} {
		if got := gallery.ImageSrc("/a/b", c.version, c.image, proxy); got != c.want {
			t.Errorf("ImageSrc(%q, %q) = %q, quiero %q", c.version, c.image, got, c.want)
		}
	}
}
