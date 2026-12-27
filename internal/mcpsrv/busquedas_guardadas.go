package mcpsrv

// Las búsquedas de código guardadas de la persona del token en MCP: es /api/v1/user/saved-searches.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type savedSearch struct {
	ID    string `json:"id"`
	Query string `json:"query"`
	Regex bool   `json:"regex"`
	Case  bool   `json:"case"`
	Word  bool   `json:"word"`
	// Proyectos de los que no avisa por tener demasiadas coincidencias, dicho en una frase.
	Warning string `json:"warning"`
	Off     bool   `json:"off"`
	URL     string `json:"url"` // solo al guardarla
}

type saveSearchInput struct {
	Query string `json:"query" jsonschema:"como en search_code, con sus filtros; proyecto:org/nombre tronco:v1 vigila otro tronco"`
	Regex bool   `json:"regex,omitempty" jsonschema:"true: expresión regular RE2"`
	Case  bool   `json:"case,omitempty" jsonschema:"true: distinguir mayúsculas"`
	Word  bool   `json:"word,omitempty" jsonschema:"true: solo palabras completas"`
	idemInput
}

type savedSearchRef struct {
	ID string `json:"id" jsonschema:"el id que da saved_searches"`
}

func registerSavedSearches(srv *mcp.Server, s *session) {
	add(srv, "saved_searches", "Ver mis búsquedas guardadas", "Las búsquedas de código guardadas de la persona, que le avisan cuando aparece algo nuevo. Solo con el token de una persona.", true, s.savedSearches)
	addCreate(srv, "save_search", "Guardar una búsqueda", "Guarda una búsqueda de código que avisa de líneas nuevas. Token de persona con user.community.", s.saveSearch)
	add(srv, "delete_saved_search", "Quitar una búsqueda guardada", "Deja de avisar de una búsqueda guardada.", false, s.deleteSavedSearch)
	registerSearchEvolution(srv, s) // busquedas_evolucion.go
}

const savedSearchesPath = "/api/v1/user/saved-searches"

func (t *text) savedSearch(x savedSearch) {
	var opts []string
	for name, on := range map[string]bool{"regex": x.Regex, "mayúsculas": x.Case, "palabra": x.Word} {
		if on {
			opts = append(opts, name)
		}
	}
	extra := ""
	if len(opts) > 0 {
		extra = " (" + strings.Join(opts, ", ") + ")"
	}
	t.line("- %s: %s%s", x.ID, t.inline(x.Query, searchLine), extra)
	if x.Off {
		t.line("  apagada, no avisa: el token con el que se guardó se revocó o venció. Quítala (delete_saved_search) y guárdala otra vez.")
	}
	if x.Warning != "" {
		t.line("  %s", t.inline(x.Warning, searchLine))
	}
}

func (s *session) savedSearches(ctx context.Context, _ struct{}) (string, error) {
	var d struct {
		Searches []savedSearch `json:"searches"`
	}
	if err := s.get(ctx, savedSearchesPath, &d); err != nil {
		return "", err
	}
	t := &text{}
	if len(d.Searches) == 0 {
		t.line("No hay búsquedas guardadas.")
	}
	for _, x := range d.Searches {
		t.savedSearch(x)
	}
	return t.finish(), nil
}

func (s *session) saveSearch(ctx context.Context, in saveSearchInput) (string, error) {
	if strings.TrimSpace(in.Query) == "" {
		return "", errors.New("falta «query», el texto que buscas")
	}
	var x savedSearch
	body := map[string]any{"query": in.Query, "regex": in.Regex, "case": in.Case, "word": in.Word}
	if err := s.call(ctx, http.MethodPost, savedSearchesPath, body, &x); err != nil {
		return "", err
	}
	t := &text{}
	t.line("Guardada. Avisa de lo que aparezca desde ahora.")
	t.savedSearch(x)
	if x.URL != "" {
		t.line("%s", t.inline(x.URL, 300))
	}
	t.line("Para deshacerlo: delete_saved_search con id=%s.", t.inline(x.ID, 40))
	return t.finish(), nil
}

func (s *session) deleteSavedSearch(ctx context.Context, in savedSearchRef) (string, error) {
	if in.ID == "" {
		return "", errors.New("falta «id»")
	}
	if err := s.call(ctx, http.MethodDelete, savedSearchesPath+"/"+url.PathEscape(in.ID), nil, nil); err != nil {
		return "", err
	}
	return s.dice("Quitada."), nil
}
