package mcpsrv

// watch_code: las funciones y líneas que avisan a la persona del token cuando cambian. Todo lo decide /api/v1.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type codeWatchInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Path    string `json:"path,omitempty" jsonschema:"para añadir: el archivo"`
	Symbol  string `json:"symbol,omitempty" jsonschema:"para añadir: la función o el tipo, «nombre» o «Tipo.nombre»"`
	Lines   string `json:"lines,omitempty" jsonschema:"para añadir sin symbol: 10 o 10-30; con symbol, la línea elige entre varias definiciones"`
	Users   bool   `json:"with_users,omitempty" jsonschema:"al añadir con symbol: que el aviso diga quién la usa"`
	Remove  string `json:"remove,omitempty" jsonschema:"id de lo que dejas de seguir"`
}

type codeWatchItem struct {
	ID        string `json:"id"`
	Path      string `json:"path"`
	Symbol    string `json:"symbol"`
	FromLine  int    `json:"from_line"`
	ToLine    int    `json:"to_line"`
	WholeFile bool   `json:"whole_file"`
	WithUsers bool   `json:"with_users"`
}

func registerCodeWatch(srv *mcp.Server, s *session) {
	add(srv, "watch_code", "Funciones y líneas vigiladas", "Funciones o líneas que te avisan al cambiar; sin más datos, las enseña. path con symbol o lines añade; remove quita. Solo personas; cambiarlas pide project.comment.", false, s.watchCode)
}

func (s *session) watchCode(ctx context.Context, in codeWatchInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	base += "/code-watch"
	switch {
	case in.Remove != "":
		if err := s.call(ctx, http.MethodDelete, base+"/"+url.PathEscape(in.Remove), nil, nil); err != nil {
			return "", err
		}
	case in.Path != "":
		from, to, err := lineSpan(in.Lines)
		if err != nil {
			return "", err
		}
		body := map[string]any{"path": in.Path, "symbol": in.Symbol, "from_line": from, "to_line": to, "with_users": in.Users}
		if err := s.call(ctx, http.MethodPost, base, body, nil); err != nil {
			return "", err
		}
	case in.Symbol != "" || in.Lines != "" || in.Users:
		return "", errors.New("para añadir hace falta «path», el archivo: no se añadió nada")
	}
	var d struct {
		Watches []codeWatchItem `json:"watches"`
	}
	if err := s.get(ctx, base, &d); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	if len(d.Watches) == 0 {
		t.line("%s", s.dice("No sigues funciones ni líneas."))
	}
	for _, w := range d.Watches {
		what := "líneas " + strconv.Itoa(w.FromLine) + "-" + strconv.Itoa(w.ToLine)
		if w.Symbol != "" {
			what = "«" + t.inline(w.Symbol, 250) + "»"
		}
		if w.WithUsers {
			what += " (dice quién la usa)"
		}
		if w.WholeFile {
			what += " (no se pudo seguir: avisa cualquier cambio del archivo)"
		}
		t.line("- %s %s: %s", w.ID, t.path(w.Path), what)
	}
	return t.finish(), nil
}
