package mcpsrv

// Integridad de la instalación: GET /api/v1/instance/integrity. Solo para la persona que la administra.

import (
	"context"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerInstanceIntegrity(srv *mcp.Server, s *session) {
	add(srv, "instance_integrity", "Integridad de la instalación", "Si están en jig y en disco los repositorios y archivos que dice la base, y qué hacer con lo que falte o sobre. Solo el administrador de la instalación, con token sin recortar e instance.manage.", true, s.instanceIntegrity)
	add(srv, "start_instance_integrity", "Comprobar la integridad en segundo plano", "Arranca sin esperar la comprobación de integridad de toda la instalación; resultado en instance_integrity con last. Solo el administrador de la instalación, con token sin recortar e instance.manage.", false, s.startInstanceIntegrity)
}

type instanceIntegrityIn struct {
	textInput
	Last bool `json:"last,omitempty" jsonschema:"true: la última que terminó en segundo plano, sin comprobar ahora"`
}

type startInstanceIntegrityIn struct{}

func (s *session) startInstanceIntegrity(ctx context.Context, _ startInstanceIntegrityIn) (string, error) {
	var out struct {
		Started bool `json:"started"`
	}
	if err := s.call(ctx, http.MethodPost, "/api/v1/instance/integrity", nil, &out); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	if out.Started {
		t.line("%s", s.dice("Comprobación en marcha. Cuando termine: instance_integrity con last."))
	} else {
		t.line("%s", s.dice("Ya había una en marcha."))
	}
	return t.finish(), nil
}

func (s *session) instanceIntegrity(ctx context.Context, in instanceIntegrityIn) (string, error) {
	type informe struct {
		OK       bool `json:"ok"`
		Complete bool `json:"complete"`
		Groups   []struct {
			Name     string `json:"name"`
			Total    int    `json:"total"`
			Good     int    `json:"good"`
			Bad      int    `json:"bad"`
			Warnings int    `json:"warnings"`
			Remedy   string `json:"remedy"`
			Error    string `json:"error"`
			Problems []struct {
				ID      string `json:"id"`
				Problem string `json:"problem"`
			} `json:"problems"`
		} `json:"groups"`
	}
	var out informe
	t := newText(ctx, in.textInput)
	if in.Last {
		var last struct {
			Running    bool     `json:"running"`
			FinishedAt string   `json:"finished_at"`
			Report     *informe `json:"report"`
		}
		if err := s.get(ctx, "/api/v1/instance/integrity/last", &last); err != nil {
			return "", err
		}
		if last.Running {
			t.line("Hay una comprobación en marcha.")
		}
		if last.Report == nil {
			t.line("Todavía no terminó ninguna en segundo plano.")
			return t.finish(), nil
		}
		t.line("Terminada: %s", last.FinishedAt)
		out = *last.Report
	} else if err := s.get(ctx, "/api/v1/instance/integrity", &out); err != nil {
		return "", err
	}
	switch {
	case !out.OK:
		t.line("Faltan cosas o están dañadas.")
	case !out.Complete:
		t.line("Nada perdido en lo revisado, pero no se revisó todo.")
	default:
		t.line("Todo lo que dice la base está.")
	}
	for _, g := range out.Groups {
		t.line("- %s: %d revisados, %d bien, %d mal, %d avisos. %s", g.Name, g.Total, g.Good, g.Bad, g.Warnings, g.Error)
		for _, p := range g.Problems {
			t.line("  %s %s", p.Problem, p.ID)
		}
		if more := g.Bad + g.Warnings - len(g.Problems); more > 0 && len(g.Problems) > 0 {
			t.line("  Hay más: %d que no se enumeran.", more)
		}
		if g.Bad+g.Warnings > 0 {
			t.line("  Arreglo: %s", g.Remedy)
		}
	}
	return t.finish(), nil
}
