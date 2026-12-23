package openapi

import (
	"path"
	"strings"

	"jighub/internal/ajeno"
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

func field(b *strings.Builder, f Field) {
	b.WriteString("- " + code(f.Name))
	var notes []string
	if f.In != "" {
		notes = append(notes, "en "+plain(f.In))
	}
	if f.Type != "" {
		notes = append(notes, code(f.Type))
	}
	if f.Required {
		notes = append(notes, "obligatorio")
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
// que cambia en la API y no por líneas de YAML.
func Markdown(data []byte) (out []byte, err error) {
	defer ajeno.Red("openapi.markdown", func(e error) { out, err = nil, e })
	return markdownHere(data)
}

func markdownHere(data []byte) ([]byte, error) {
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
		b.WriteString("Servidor: " + code(s) + "\n\n")
	}
	for _, g := range d.Groups {
		for _, op := range g.Ops {
			b.WriteString("## " + plain(op.Method) + " " + code(op.Path) + "\n\n")
			if op.Deprecated {
				b.WriteString("**Obsoleta.**\n\n")
			}
			for _, t := range []string{op.Summary, op.Description} {
				if t != "" {
					b.WriteString(plain(t) + "\n\n")
				}
			}
			if len(op.Params) > 0 {
				b.WriteString("Parámetros:\n\n")
				for _, f := range op.Params {
					field(&b, f)
				}
				b.WriteString("\n")
			}
			if op.Body != "" {
				b.WriteString("Cuerpo de la petición: " + code(op.Body) + "\n\n")
			}
			if len(op.Responses) > 0 {
				b.WriteString("Respuestas:\n\n")
				for _, r := range op.Responses {
					field(&b, Field{Name: r.Code, Type: r.Type, Description: r.Description})
				}
				b.WriteString("\n")
			}
		}
	}
	for _, s := range d.Schemas {
		b.WriteString("## Esquema " + code(s.Name) + "\n\n")
		if s.Type != "" {
			b.WriteString(code(s.Type) + "\n\n")
		}
		if s.Description != "" {
			b.WriteString(plain(s.Description) + "\n\n")
		}
		for _, f := range s.Fields {
			field(&b, f)
		}
		b.WriteString("\n")
	}
	if d.Cut {
		b.WriteString("No sale todo: la descripción es demasiado grande.\n")
	}
	return []byte(b.String()), nil
}
