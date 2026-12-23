package mcpsrv

// La ayuda de la instalación para un agente: buscar y leer, sobre GET /api/v1/help. El texto es de jighub, no de otra
// persona: va sin marcas de texto ajeno.

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// helpChunk es cuánto texto de una página se entrega por llamada; el resto se pide con `offset`.
const helpChunk = 12000

var reHelpName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

type helpSearchIn struct {
	Query string `json:"query,omitempty" jsonschema:"lo que quieres saber, con pocas palabras (todas deben aparecer); vacío: el índice"`
}

type helpReadIn struct {
	Page   string `json:"page" jsonschema:"el nombre de la página, el final de /ayuda/<nombre>; con #apartado, solo ese apartado"`
	Offset int    `json:"offset,omitempty" jsonschema:"desde qué carácter seguir leyendo una página larga"`
}

type helpEntry struct {
	Page    string `json:"page"`
	Title   string `json:"title"`
	Summary string `json:"summary"`
	Group   string `json:"group"`
	Snippet string `json:"snippet"`
	Body    string `json:"body"`
	Section string `json:"section"`
	Anchor  string `json:"anchor"`
}

func registerHelpTools(srv *mcp.Server, s *session) {
	add(srv, "search_help", "Buscar en la ayuda", "Busca en la ayuda de esta instalación (cómo se hace algo en jighub y en jig). Sin query, el índice. Después, read_help con el nombre de la página.", true, s.searchHelp)
	add(srv, "read_help", "Leer una página de la ayuda", "El texto de una página de la ayuda. Úsala antes de adivinar cómo funciona algo aquí.", true, s.readHelp)
	registerWhatsNew(srv, s) // novedades_version.go
}

func (s *session) searchHelp(ctx context.Context, in helpSearchIn) (string, error) {
	path := "/api/v1/help"
	q := strings.TrimSpace(in.Query)
	if q != "" {
		path += "?q=" + url.QueryEscape(q)
	}
	var out struct {
		Data []helpEntry `json:"data"`
	}
	if err := s.get(ctx, path, &out); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	if len(out.Data) == 0 {
		t.line("Nada con «%s». Prueba con menos palabras, o sin query para ver el índice.", oneLine(q, 80))
		return t.finish(), nil
	}
	group := ""
	for _, e := range out.Data {
		switch {
		case q != "" && e.Anchor != "":
			t.line("%s#%s: %s, apartado «%s». %s", e.Page, e.Anchor, e.Title, e.Section, oneLine(e.Snippet, 220))
		case q != "":
			t.line("%s: %s. %s", e.Page, e.Title, oneLine(e.Snippet, 220))
		default:
			if e.Group != group {
				group = e.Group
				t.line("\n%s", group)
			}
			t.line("- %s: %s", e.Page, e.Title)
		}
	}
	return t.finish(), nil
}

func (s *session) readHelp(ctx context.Context, in helpReadIn) (string, error) {
	name, anchor, _ := strings.Cut(strings.TrimPrefix(strings.TrimSpace(in.Page), "/ayuda/"), "#")
	if !reHelpName.MatchString(name) || anchor != "" && !reHelpName.MatchString(anchor) {
		return "", errors.New("«page» es el nombre de una página de la ayuda, por ejemplo tokens o tokens#apartado; search_help los dice")
	}
	path := "/api/v1/help/" + name
	if anchor != "" {
		path += "?section=" + anchor
	}
	var e helpEntry
	if err := s.get(ctx, path, &e); err != nil {
		return "", err
	}
	body := []rune(e.Body)
	from := min(max(in.Offset, 0), len(body))
	to := min(from+helpChunk, len(body))
	t := newText(ctx, textInput{})
	if from == 0 && anchor == "" {
		t.line("%s. %s\n", e.Title, e.Summary)
	} else if from == 0 {
		t.line("%s, apartado «%s». La página entera: page=%s.\n", e.Title, e.Section, name)
	}
	t.line("%s", strings.TrimRight(string(body[from:to]), "\n"))
	if to < len(body) {
		t.line("Faltan %s caracteres: sigue con offset=%d.", strconv.Itoa(len(body)-to), to)
	}
	return t.finish(), nil
}
