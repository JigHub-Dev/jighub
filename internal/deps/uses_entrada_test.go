package deps

import (
	"context"
	"testing"

	"github.com/google/uuid"
)

// Lo que no puede estar guardado se contesta vacío sin preguntar a la base (aquí no hay ninguna): ni error ni filas.
func TestUsesNoConsultaConEntradaImposible(t *testing.T) {
	uno := []uuid.UUID{uuid.New()}
	for caso, x := range map[string]struct {
		projects                 []uuid.UUID
		ecosystem, name, version string
	}{
		"sin proyectos que se puedan leer": {nil, "", "x", ""},
		"sin nombre":                       {uno, "", "  ", ""},
		"nulo en el nombre":                {uno, "", "a\x00b", ""},
		"nombre que no es UTF-8":           {uno, "", "a\xffb", ""},
		"ecosistema que no es UTF-8":       {uno, "\xff", "x", ""},
		"versión que no es UTF-8":          {uno, "", "x", "\xc3"},
	} {
		out, more, err := (&Service{}).Uses(context.Background(), x.projects, x.ecosystem, x.name, x.version, 10)
		if err != nil || more || len(out) != 0 {
			t.Errorf("%s: %v %v %v", caso, out, more, err)
		}
	}
}
