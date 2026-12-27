package celdas

// La entrada común de la web y de la API: qué se compara por celdas y cómo, por el nombre del archivo.

import (
	"context"
	"path"
	"strings"

	"jighub/internal/idioma"
	"jighub/internal/marcado"
	"jighub/internal/md"
	"jighub/internal/openapi"
	"jighub/internal/textos"
)

// KindOf es «tabla», «cuaderno» o "" si de ese archivo no hay comparación por celdas.
func KindOf(file string) string {
	switch Noun(file) {
	case "fila":
		return "tabla"
	case "celda":
		return "cuaderno"
	}
	// Un markdown, además de por líneas, se ve por bloques ya pintados (documento.go). No tiene Noun: se comenta en sus líneas.
	if md.IsFile(file) || marcado.Converter(file) != nil || Drawing(file) != "" || openapi.Name(file) {
		return "documento"
	}
	return ""
}

// Drawing es «geojson», «topojson», «stl» o «mermaid» si el archivo además se ve dibujado (un mapa, una pieza o un
// diagrama), o "".
func Drawing(file string) string {
	switch ext := strings.ToLower(path.Ext(file)); ext {
	case ".geojson", ".topojson", ".stl":
		return ext[1:]
	case ".mmd", ".mermaid":
		return "mermaid"
	}
	return ""
}

// OtherKind es la respuesta cuando antes era otro tipo de archivo: la versión de antes no se lee como la de ahora.
func OtherKind(file, old string) Result {
	return Result{Kind: KindOf(file), Why: textos.RevisionCompararCompararOtroTipo.T(enEspanol(), path.Base(old))}
}

// WhyIn es res.Why en el idioma de ctx, para lo que se pone aquí; lo demás sale como está. Result va en español: lo lee la API.
func WhyIn(ctx context.Context, res Result, old string) string {
	switch res.Why {
	case textos.RevisionCompararCompararOtroTipo.T(enEspanol(), path.Base(old)):
		return textos.RevisionCompararCompararOtroTipo.T(ctx, path.Base(old))
	case textos.RevisionCompararCompararNoOpenAPI.En(idioma.ES):
		return textos.RevisionCompararCompararNoOpenAPI.T(ctx)
	}
	// Los de internal/comparar, que llegan aquí en español.
	for _, t := range []idioma.Texto{textos.RevisionCompararCompararNoCorriente, textos.RevisionAgentesCeldasGrande, textos.RevisionCompararCompararMismoContenido, textos.RevisionAgentesCeldasClave} {
		if res.Why == t.En(idioma.ES) {
			return t.T(ctx)
		}
	}
	return res.Why
}

func enEspanol() context.Context { return idioma.Con(context.Background(), string(idioma.ES)) }

// asMarkdown es data como Markdown si el archivo es un reStructuredText o un AsciiDoc; nil sigue siendo «no existe».
func asMarkdown(name string, data []byte) []byte {
	convert := marcado.Converter(name)
	if convert == nil || data == nil {
		return data
	}
	return append([]byte{}, convert(data)...)
}

// apis compara dos descripciones de API por sus operaciones y esquemas (openapi.Markdown).
func apis(ctx context.Context, old, file string, before, after []byte) Result {
	read := func(name string, data []byte) ([]byte, bool) {
		if data == nil || !openapi.Name(name) {
			return nil, data == nil
		}
		out, err := openapi.MarkdownCtx(ctx, data)
		return out, err == nil
	}
	a, okA := read(old, before)
	b, okB := read(file, after)
	if !okA || !okB {
		return Result{Kind: "documento", Why: textos.RevisionCompararCompararNoOpenAPI.En(idioma.ES)}
	}
	return Documents(ctx, a, b)
}

// Compare compara dos versiones ya leídas de un archivo; old es el nombre que tenía y nil es «no existe».
func Compare(ctx context.Context, old, file string, before, after []byte) Result {
	if KindOf(old) != KindOf(file) || Drawing(old) != Drawing(file) {
		return OtherKind(file, old)
	}
	switch KindOf(file) {
	case "cuaderno":
		return Notebooks(ctx, before, after)
	case "documento":
		if lang := Drawing(file); lang != "" {
			return Drawings(ctx, lang, before, after)
		}
		if openapi.Name(old) || openapi.Name(file) {
			return apis(ctx, old, file, before, after)
		}
		return Documents(ctx, asMarkdown(old, before), asMarkdown(file, after))
	}
	sep := func(rel string) rune {
		if strings.EqualFold(path.Ext(rel), ".tsv") {
			return '\t'
		}
		return 0 // se detecta
	}
	return Tables(ctx, before, after, sep(old), sep(file))
}
