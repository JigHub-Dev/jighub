package mcpsrv

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"

	"jighub/internal/declarado"
	"jighub/internal/firmado"
)

// list_changes: los cambios de un proyecto, o los que tocaron un archivo o carpeta, filtrados por agente, persona y fechas. Es GET
// …/changes, con sus permisos y topes; aquí solo se pasa a texto corto. Agente, persona y motivo son texto ajeno.

type listChangesInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Path    string `json:"path,omitempty" jsonschema:"solo los que tocaron este archivo o carpeta (ruta exacta; una carpeta que ya no existe, acabada en /)"`
	Agent   string `json:"agent,omitempty" jsonschema:"solo los de este agente"`
	Person  string `json:"person,omitempty" jsonschema:"solo los de esta persona, tal como aparece en el cambio"`
	Kind    string `json:"kind,omitempty" jsonschema:"solo de ese tipo: land, revert o import"`
	Task    string `json:"task,omitempty" jsonschema:"solo los de tareas cuyo nombre contiene esto"`
	Since   string `json:"since,omitempty" jsonschema:"desde: AAAA-MM-DD (UTC), hace 2h, 3d…, @N o un marcador como @verde"`
	Until   string `json:"until,omitempty" jsonschema:"hasta: con los mismos formatos; una fecha entra entera"`
	Review  string `json:"review,omitempty" jsonschema:"solo los de ese estado de revisión: sin-revisar, con-reparos, revisado o reparos-resueltos"`
	After   string `json:"after,omitempty" jsonschema:"cursor de la respuesta anterior"`
	Label   string `json:"label,omitempty" jsonschema:"solo los que llevan estas etiquetas, separadas por comas"`
	// MissingIn responde «qué le falta a v1»: con label, los arreglos.
	MissingIn string `json:"missing_in,omitempty" jsonschema:"tronco de una versión: solo los @N de principal que no tiene (para llevarlos con graft_change)"`
	Area      string `json:"area,omitempty" jsonschema:"con missing_in: program (tocan el programa), tests (solo pruebas) o docs (solo documentación)"`
	Trunk     string `json:"trunk,omitempty" jsonschema:"la historia de ese tronco de versión; sin él, principal"`
	Paths     bool   `json:"paths,omitempty" jsonschema:"true: de cada cambio, qué archivos tocó (dentro de path, si lo das); solo principal"`
	textInput
}

func (s *session) listChanges(ctx context.Context, in listChangesInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	q := url.Values{"limit": {"30"}}
	for k, v := range map[string]string{"path": in.Path, "agent": in.Agent, "human": in.Person, "since": in.Since, "until": in.Until, "review": in.Review, "cursor": in.After, "label": in.Label, "missing_in": in.MissingIn, "area": in.Area, "task": in.Task, "trunk": in.Trunk, "kind": in.Kind} {
		if strings.TrimSpace(v) != "" {
			q.Set(k, strings.TrimSpace(v))
		}
	}
	if in.Paths {
		q.Set("paths", "true")
	}
	var d page[struct {
		Paths []struct {
			Path string `json:"path"`
			Op   string `json:"op"`
		} `json:"paths"`
		PathsTotal       int        `json:"paths_total"`
		Area             string     `json:"area"`
		Tx               uint64     `json:"tx"`
		Kind             string     `json:"kind"`
		Agent            string     `json:"agent"`
		Human            string     `json:"human"`
		Motive           string     `json:"motive"`
		CreatedAt        *time.Time `json:"created_at"`
		declarado.Campos            // solo en un cambio subido con jig
		firmado.Otros               // en lo unido desde una propuesta
	}]
	if err := s.get(ctx, base+"/changes?"+q.Encode(), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	switch {
	case len(d.Data) == 0 && d.Next == "":
		t.line("Ningún cambio con eso.")
		if strings.TrimSpace(in.Path) != "" { // una ruta mal escrita no da error: solo no tiene historia
			t.line("Si la ruta no es esa, búscala con find_files (o con deleted_files, si ya no está).")
		}
	case len(d.Data) == 0:
		t.line("Nada en el tramo mirado; queda historia.")
	default:
		if in.Trunk != "" {
			t.line("Del tronco %s; su ficha: trunk_status con change y trunk.", t.inline(in.Trunk, 80))
		}
		t.line("%d cambio(s), del más nuevo al más viejo.", len(d.Data))
		t.open()
		for _, c := range d.Data {
			who := t.path(c.Junto(c.Agent))
			if c.Human != "" && c.Human != c.Agent {
				who += " (de " + t.path(c.Human) + ")"
			}
			date := ""
			if c.CreatedAt != nil {
				date = " " + c.CreatedAt.UTC().Format(time.DateOnly)
			}
			kind := ""
			if c.Kind == "revert" {
				kind = " [reversión]"
			}
			kind += c.Marcas()
			switch c.Area {
			case "program":
				kind += " [toca el programa]"
			case "tests":
				kind += " [solo pruebas]"
			case "docs":
				kind += " [solo documentación]"
			}
			t.line("@%s%s%s %s: %s", strconv.FormatUint(c.Tx, 10), date, kind, who, clip(t.path(c.Motive), changeLine))
			for _, f := range c.Paths {
				t.line("  %s %s", t.inline(f.Op, 10), t.path(f.Path))
			}
			if more := c.PathsTotal - len(c.Paths); more > 0 {
				t.line("  y %d archivo(s) más", more)
			}
		}
		t.close()
	}
	if d.Next != "" {
		t.line("Quedan más: repite con after=%q.", d.Next)
	} else if in.Trunk == "" {
		s.formerName(ctx, t, base, strings.TrimSpace(in.Path))
	}
	return t.finish(), nil
}
