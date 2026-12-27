// La referencia de la API va aparte: solo la usa web, y así un cambio en internal/api no recompila las demás vistas.
package vapi

import (
	"context"
	"github.com/a-h/templ"
	"html"
	"io"
	"strings"

	"jighub/internal/api"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/webhooks"
)

// APIDocsVM es la página de referencia de la API (/api/). Sale de la misma especificación que /api/v1/openapi.json.
type APIDocsVM struct {
	vbase.Page
	Spec    api.Spec
	BaseURL string
	Types   []webhooks.Type
	Schemas []*api.Schema
	Samples map[string]string
	Retries []string
}

// refInline pinta un texto de la especificación: `código` entre comillas inversas y **negrita**, escapados.
func refInline(s string) templ.Component {
	return templ.ComponentFunc(func(ctx context.Context, w io.Writer) error {
		var b strings.Builder
		for i, part := range strings.Split(s, "`") {
			if i%2 == 1 {
				b.WriteString("<code>" + html.EscapeString(part) + "</code>")
				continue
			}
			for j, seg := range strings.Split(part, "**") {
				if j%2 == 1 {
					b.WriteString("<b>" + html.EscapeString(seg) + "</b>")
				} else {
					b.WriteString(html.EscapeString(seg))
				}
			}
		}
		_, err := io.WriteString(w, b.String())
		return err
	})
}

// refType es el tipo de un campo para la tabla de la referencia.
func refType(ctx context.Context, sc *api.Schema) string {
	if sc == nil {
		return ""
	}
	t := ""
	switch {
	case sc.Name != "":
		t = sc.Name
	case sc.Kind == "array":
		t = "array<" + refType(ctx, sc.Elem) + ">"
	case sc.Kind == "object" && sc.Map:
		t = "map<" + refType(ctx, sc.Elem) + ">"
	case sc.Kind == "object":
		t = "object"
	case sc.Format == "date-time":
		t = textos.ProyectoAjustesAPIFechaISO.T(ctx)
	case sc.Kind == "any":
		t = textos.ProyectoAjustesAPICualquiera.T(ctx)
	default:
		t = sc.Kind
	}
	if sc.Nullable {
		t += " | null"
	}
	return t
}

// refFields son las filas de primer nivel de un esquema (el elemento si es una lista).
func refFields(sc *api.Schema) []api.Field {
	for sc != nil && sc.Kind == "array" {
		sc = sc.Elem
	}
	if sc == nil || sc.Kind != "object" || sc.Map {
		return nil
	}
	return sc.Fields
}

// refRef devuelve el esquema con nombre al que apunta un campo (para enlazarlo), o "".
func refRef(sc *api.Schema) string {
	for sc != nil && (sc.Kind == "array" || sc.Map) && sc.Elem != nil {
		sc = sc.Elem
	}
	if sc != nil && sc.Name != "" {
		return sc.Name
	}
	return ""
}

func refMethodKind(m string) string {
	switch m {
	case "GET":
		return "info"
	case "POST":
		return "accion"
	case "DELETE":
		return "peligro"
	}
	return "aviso"
}

func refAnchor(id string) string { return "op-" + id }
