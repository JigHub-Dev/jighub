package openapi

import (
	"context"
	"path"
	"strings"

	"jighub/internal/ajeno"
	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// Name dice si el nombre es el de una descripción OpenAPI: openapi.yaml, swagger.json o x.openapi.yml.
func Name(rel string) bool {
	name := strings.ToLower(path.Base(rel))
	ext := path.Ext(name)
	if ext != ".json" && ext != ".yaml" && ext != ".yml" {
		return false
	}
	stem := strings.TrimSuffix(name, ext)
	return stem == "openapi" || stem == "swagger" || strings.HasSuffix(stem, ".openapi") || strings.HasSuffix(stem, ".swagger")
}

// plain es un texto ajeno como texto de markdown: en una línea y con la puntuación escapada, sin poder abrir ningún formato.
func plain(s string) string {
	var b strings.Builder
	for _, r := range strings.Join(strings.Fields(s), " ") {
		if r < 0x80 && strings.ContainsRune("!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~", r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// code es un texto ajeno como tramo de código: en una línea y sin las comillas que lo cerrarían.
func code(s string) string {
	s = strings.ReplaceAll(strings.Join(strings.Fields(s), " "), "`", "'")
	if s == "" {
		return ""
	}
	return "` " + s + " `"
}

func field(ctx context.Context, b *strings.Builder, f Field) {
	b.WriteString("- " + code(f.Name))
	var notes []string
	if f.In != "" {
		notes = append(notes, textos.CodigoVerEnParam.T(ctx, plain(f.In)))
	}
	if f.Type != "" {
		notes = append(notes, code(f.Type))
	}
	if f.Required {
		notes = append(notes, textos.CodigoVerObligatorio.T(ctx))
	}
	if len(notes) > 0 {
		b.WriteString(" (" + strings.Join(notes, ", ") + ")")
	}
	if f.Description != "" {
		b.WriteString(": " + plain(f.Description))
	}
	b.WriteString("\n")
}

// Markdown es la descripción como documento, un apartado por operación y por esquema: así dos versiones se comparan por lo
// que cambia en la API y no por líneas de YAML. Sale en español; la web usa MarkdownCtx.
func Markdown(data []byte) ([]byte, error) {
	return MarkdownCtx(idioma.Con(context.Background(), string(idioma.ES)), data)
}

// MarkdownCtx es Markdown con las palabras propias en el idioma de ctx.
func MarkdownCtx(ctx context.Context, data []byte) (out []byte, err error) {
	defer ajeno.Red("openapi.markdown", func(e error) { out, err = nil, e })
	return markdownHere(ctx, data)
}

func markdownHere(ctx context.Context, data []byte) ([]byte, error) {
	d, err := Parse(data)
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	b.WriteString("# " + plain(d.Title) + " " + plain(d.Version) + "\n\n")
	if d.Description != "" {
		b.WriteString(plain(d.Description) + "\n\n")
	}
	for _, s := range d.Servers {
		b.WriteString(textos.CodigoVerServidor.T(ctx, code(s)) + "\n\n")
	}
	for _, g := range d.Groups {
		for _, op := range g.Ops {
			b.WriteString("## " + plain(op.Method) + " " + code(op.Path) + "\n\n")
			if op.Deprecated {
				b.WriteString("**" + textos.CodigoVerObsoleta.T(ctx) + "**\n\n")
			}
			for _, t := range []string{op.Summary, op.Description} {
				if t != "" {
					b.WriteString(plain(t) + "\n\n")
				}
			}
			if len(op.Params) > 0 {
				b.WriteString(textos.CodigoVerParametros.T(ctx) + "\n\n")
				for _, f := range op.Params {
					field(ctx, &b, f)
				}
				b.WriteString("\n")
			}
			if op.Body != "" {
				b.WriteString(textos.CodigoVerCuerpoPeticion.T(ctx) + " " + code(op.Body) + "\n\n")
			}
			if len(op.Responses) > 0 {
				b.WriteString(textos.CodigoVerRespuestas.T(ctx) + "\n\n")
				for _, r := range op.Responses {
					field(ctx, &b, Field{Name: r.Code, Type: r.Type, Description: r.Description})
				}
				b.WriteString("\n")
			}
		}
	}
	for _, s := range d.Schemas {
		b.WriteString("## " + textos.CodigoVerEsquema.T(ctx) + " " + code(s.Name) + "\n\n")
		if s.Type != "" {
			b.WriteString(code(s.Type) + "\n\n")
		}
		if s.Description != "" {
			b.WriteString(plain(s.Description) + "\n\n")
		}
		for _, f := range s.Fields {
			field(ctx, &b, f)
		}
		b.WriteString("\n")
	}
	if d.Cut {
		b.WriteString(textos.CodigoVerAPICortada.T(ctx) + "\n")
	}
	return []byte(b.String()), nil
}
