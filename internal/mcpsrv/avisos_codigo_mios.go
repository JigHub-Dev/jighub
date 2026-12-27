package mcpsrv

// my_code_watches: las rutas, funciones y líneas que sigue la persona del token en todos sus proyectos. Todo lo decide /api/v1.

import (
	"context"
	"net/http"
	"net/url"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type myCodeWatchesInput struct {
	Remove string `json:"remove,omitempty" jsonschema:"id de lo que dejas de seguir"`
}

func registerMyCodeWatches(srv *mcp.Server, s *session) {
	add(srv, "my_code_watches", "Lo que sigo en el código", "Rutas, funciones y líneas que te avisan, de todos tus proyectos; remove quita una por su id. Solo personas; quitar pide user.notifications.", false, s.myCodeWatches)
}

func (s *session) myCodeWatches(ctx context.Context, in myCodeWatchesInput) (string, error) {
	if in.Remove != "" {
		if err := s.call(ctx, http.MethodDelete, "/api/v1/user/watches/"+url.PathEscape(in.Remove), nil, nil); err != nil {
			return "", err
		}
	}
	var d struct {
		Watches []struct {
			ID       string `json:"id"`
			Kind     string `json:"kind"`
			Project  string `json:"project"`
			Path     string `json:"path"`
			Symbol   string `json:"symbol"`
			FromLine int    `json:"from_line"`
			ToLine   int    `json:"to_line"`
			Hidden   bool   `json:"hidden"`
		} `json:"watches"`
	}
	if err := s.get(ctx, "/api/v1/user/watches", &d); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	if len(d.Watches) == 0 {
		t.line("%s", s.dice("No sigues rutas, funciones ni líneas."))
		return t.finish(), nil
	}
	for _, w := range d.Watches {
		if w.Hidden {
			t.line(s.dice("- %s: en un proyecto que ya no puedes leer"), w.ID)
			continue
		}
		what := ""
		switch w.Kind {
		case "funcion":
			what = ": «" + t.inline(w.Symbol, 250) + "»"
		case "lineas":
			what = ": líneas " + strconv.Itoa(w.FromLine) + "-" + strconv.Itoa(w.ToLine)
		}
		t.line("- %s %s %s%s", w.ID, t.inline(w.Project, 160), t.path(w.Path), what)
	}
	return t.finish(), nil
}
