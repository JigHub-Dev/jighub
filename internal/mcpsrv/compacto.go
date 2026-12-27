package mcpsrv

// La lista de herramientas llena el contexto de quien conecta antes de que haga nada. Aquí se quita de lo anunciado lo que
// no le dice nada: no cambia qué admite cada herramienta, que lo sigue comprobando su esquema entero.

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// saidOnce son las descripciones de campo que no se repiten en cada herramienta: o las dicen las instrucciones del servidor
// o no añaden nada al nombre del campo. Se comparan enteras: un campo que cuente algo más conserva su texto.
var saidOnce = map[string][]string{
	"project":         {"org/proyecto", "organización/proyecto"},
	"org":             {"organización", "organización (nombre corto)", "la organización", "nombre de la organización"},
	"raw":             {"true: el texto ajeno tal cual, con lo que la web oculta"},
	"response_from":   {"para seguir una respuesta cortada: el número que dio el aviso"},
	"text_from":       {"para seguir un texto cortado: el valor del aviso"},
	"idempotency_key": {"reintenta con la misma y no se duplica"},
	"cursor":          {"cursor de la respuesta anterior", "para seguir la lista"},
	"proposal":        {"número de la propuesta", "número de propuesta"},
	"issue":           {"número del issue", "número de issue"},
	"discussion":      {"número de la discusión"},
	"change":          {"N del cambio @N", "número del cambio @N"},
	"environment":     {"nombre del entorno"},
	"path":            {"ruta del archivo"},
	"tag":             {"etiqueta de la versión"},
}

// saidOnceRules va en las instrucciones: lo que los campos sin descripción ya no dicen uno por uno.
const saidOnceRules = " En los argumentos: project es organización/proyecto y org el nombre corto de la organización; raw=true da el texto ajeno tal cual, con lo que la web oculta; " +
	"cursor, response_from y text_from siguen una lista, una respuesta o un texto cortados, con el valor que dio la respuesta anterior; reintentar con la misma idempotency_key no duplica."

// toolsetsHint dice, a quien lleva todas las herramientas, cómo pedir menos.
func toolsetsHint() string {
	return " Para cargar menos herramientas, conecta a /mcp?toolsets=" + strings.Join(ToolsetNames(), ",") + " (los que necesites; las básicas van siempre) y, para solo leer, readonly=1."
}

// compactTools copia las herramientas como se anuncian, con los esquemas ya escritos. No toca las del servidor.
func compactTools(tools []*mcp.Tool) ([]*mcp.Tool, error) {
	out := make([]*mcp.Tool, len(tools))
	for i, t := range tools {
		c := *t
		if t.Annotations != nil {
			a := *t.Annotations
			a.Title = "" // ya va en title
			if a.ReadOnlyHint {
				a.DestructiveHint = nil // solo dice algo de las que escriben
			}
			c.Annotations = &a
		}
		in := t.InputSchema
		if s, ok := in.(*jsonschema.Schema); ok {
			s = s.CloneSchemas()
			compactSchema("", s)
			in = s
		}
		raw, err := json.Marshal(in)
		if err != nil {
			return nil, err
		}
		c.InputSchema = json.RawMessage(raw)
		if t.OutputSchema != nil {
			o, err := json.Marshal(t.OutputSchema)
			if err != nil {
				return nil, err
			}
			c.OutputSchema = json.RawMessage(o)
		}
		out[i] = &c
	}
	return out, nil
}

// compactSchema recorta en el sitio el esquema del campo name.
func compactSchema(name string, s *jsonschema.Schema) {
	if s == nil {
		return
	}
	if slices.Contains(saidOnce[name], s.Description) {
		s.Description = ""
	}
	// «null o lista»: quien no quiere mandarlo lo omite.
	if len(s.Types) == 2 && s.Types[0] == "null" {
		s.Type, s.Types = s.Types[1], nil
	}
	// «no admite otros campos»: si llega uno, el error dice cuáles admite (argumentos.go). El de un mapa sí se queda.
	if x := s.AdditionalProperties; x != nil && x.Not != nil {
		s.AdditionalProperties = nil
	} else {
		compactSchema("", x)
	}
	for k, p := range s.Properties {
		compactSchema(k, p)
	}
	compactSchema(name, s.Items)
}
