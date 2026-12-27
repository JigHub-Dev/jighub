package mcpsrv

// La evolución de una búsqueda guardada de la persona del token en MCP: es /api/v1/user/saved-searches/{id}/…

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// evolutionRows es cuántos puntos, los más nuevos, se escriben de cada proyecto.
const evolutionRows = 20

type searchEvolutionInput struct {
	ID  string `json:"id" jsonschema:"el id que da saved_searches"`
	CSV bool   `json:"csv,omitempty" jsonschema:"true: todos los puntos en CSV"`
}

type searchGoalInput struct {
	ID   string `json:"id" jsonschema:"el id que da saved_searches"`
	Goal *int   `json:"goal,omitempty" jsonschema:"líneas a las que se quiere llegar (0 para eliminar algo); sin él se quita la meta"`
}

type searchSampleInput struct {
	ID    string `json:"id" jsonschema:"el id que da saved_searches"`
	Since uint64 `json:"since,omitempty" jsonschema:"desde qué @N; sin él, 200 antes del último mirado"`
}

func registerSearchEvolution(srv *mcp.Server, s *session) {
	add(srv, "search_evolution", "Ver la evolución de una búsqueda", "Cuántas coincidencias tiene una búsqueda guardada en cada proyecto a lo largo de sus @N, y su meta. Solo con el token de una persona.", true, s.searchEvolution)
	add(srv, "set_search_goal", "Poner la meta de una búsqueda", "Pone o quita la meta de una búsqueda guardada; con meta se avisa cuando las coincidencias suben.", false, s.setSearchGoal)
	add(srv, "sample_search_history", "Contar cambios anteriores de una búsqueda", "Pide contar unos pocos cambios anteriores de una búsqueda guardada ceñida a un proyecto. Se cuentan en segundo plano.", false, s.sampleSearchHistory)
}

func savedSearchSub(id, sub string) (string, error) {
	if id == "" || id == "." || id == ".." {
		return "", errors.New("falta «id», el que da saved_searches")
	}
	return savedSearchesPath + "/" + url.PathEscape(id) + "/" + sub, nil
}

func (s *session) searchEvolution(ctx context.Context, in searchEvolutionInput) (string, error) {
	path, err := savedSearchSub(in.ID, "evolution")
	if err != nil {
		return "", err
	}
	if in.CSV {
		data, _, size, err := s.download(ctx, path+"?format=csv", accessCSVMax)
		if err != nil {
			return "", err
		}
		if size > accessCSVMax {
			return "", errTooLong("la evolución", accessCSVMax, "descárgala en la web")
		}
		return string(data), nil
	}
	var d struct {
		Query    string `json:"query"`
		Summary  string `json:"summary"`
		Sampling int    `json:"sampling"`
		Projects []struct {
			Project string `json:"project"`
			SeenTx  uint64 `json:"seen_tx"`
			Lines   int    `json:"lines"`
			Files   int    `json:"files"`
			Points  []struct {
				Tx      uint64 `json:"tx"`
				Lines   int    `json:"lines"`
				Files   int    `json:"files"`
				Partial bool   `json:"partial"`
			} `json:"points"`
		} `json:"projects"`
	}
	if err := s.get(ctx, path, &d); err != nil {
		return "", err
	}
	t := &text{}
	t.line("%s", t.inline(d.Query, searchLine))
	t.line("%s", t.inline(d.Summary, searchLine))
	if d.Sampling > 0 {
		t.line("Faltan %d cambios anteriores por contar.", d.Sampling)
	}
	for _, p := range d.Projects {
		t.line("- %s: %d líneas en %d archivos, mirado hasta @%d", t.inline(p.Project, 200), p.Lines, p.Files, p.SeenTx)
		from := max(len(p.Points)-evolutionRows, 0)
		if from > 0 {
			t.line("  (%d puntos anteriores: pide csv)", from)
		}
		for _, c := range p.Points[from:] {
			mark := ""
			if c.Partial {
				mark = " al menos"
			}
			t.line("  @%d:%s %d líneas, %d archivos", c.Tx, mark, c.Lines, c.Files)
		}
	}
	return t.finish(), nil
}

func (s *session) setSearchGoal(ctx context.Context, in searchGoalInput) (string, error) {
	path, err := savedSearchSub(in.ID, "goal")
	if err != nil {
		return "", err
	}
	if err := s.call(ctx, http.MethodPut, path, map[string]any{"goal": in.Goal}, nil); err != nil {
		return "", err
	}
	if in.Goal == nil {
		return s.dice("Meta quitada."), nil
	}
	return s.dice("Meta guardada: se avisará cuando las coincidencias de un proyecto suban."), nil
}

func (s *session) sampleSearchHistory(ctx context.Context, in searchSampleInput) (string, error) {
	path, err := savedSearchSub(in.ID, "sample")
	if err != nil {
		return "", err
	}
	var d struct {
		Points int `json:"points"`
	}
	if err := s.call(ctx, http.MethodPost, path, map[string]any{"since": in.Since}, &d); err != nil {
		return "", err
	}
	t := &text{}
	t.line(s.dice("Pedido: se contarán %d cambios anteriores en los próximos minutos. Míralos con search_evolution."), d.Points)
	return t.finish(), nil
}
