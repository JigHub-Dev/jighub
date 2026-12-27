package mcpsrv

// Las sugerencias a la wiki desde MCP, sobre las mismas rutas de la API. Lo escrito por otra persona va entre las marcas.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/enclaro"
)

type wikiSuggestInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Page    string `json:"page,omitempty" jsonschema:"dirección de la página que propones cambiar; vacío: una página nueva"`
	BaseRev int    `json:"base_rev,omitempty" jsonschema:"con page, el rev que dio wiki_read"`
	Title   string `json:"title,omitempty" jsonschema:"título; obligatorio en una página nueva"`
	Body    string `json:"body" jsonschema:"texto completo en Markdown (hasta 256 KiB); con page, sustituye al de la página"`
	Note    string `json:"note,omitempty" jsonschema:"por qué del cambio, en una línea"`
	idemInput
}

type wikiSuggestionsInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Number  int    `json:"number,omitempty" jsonschema:"una sugerencia, con su texto y la diferencia; sin él, la lista"`
	State   string `json:"state,omitempty" jsonschema:"en la lista: abierta, aceptada, rechazada o retirada"`
	cursorInput
	textInput
	restInput // corte.go
}

type wikiResolveInput struct {
	Project   string `json:"project" jsonschema:"org/proyecto"`
	Number    int    `json:"number" jsonschema:"número de la sugerencia"`
	Accept    bool   `json:"accept,omitempty" jsonschema:"true la acepta; false la rechaza y pide reason"`
	BaseRev   int    `json:"base_rev,omitempty" jsonschema:"al aceptar un cambio, la versión vigente (rev) que dio wiki_suggestions"`
	Overwrite bool   `json:"overwrite,omitempty" jsonschema:"confirma reemplazar lo que la página cambió después de la sugerencia"`
	Reason    string `json:"reason,omitempty" jsonschema:"al rechazar, el motivo (hasta 500 caracteres)"`
}

type wikiSuggestion struct {
	Number    int       `json:"number"`
	New       bool      `json:"new"`
	Page      string    `json:"page"`
	PageTitle string    `json:"page_title"`
	Title     string    `json:"title"`
	Note      string    `json:"note"`
	By        string    `json:"by"`
	ByKind    string    `json:"by_kind"`
	State     string    `json:"state"`
	Reason    string    `json:"reason"`
	Rev       int       `json:"rev"`
	Stale     bool      `json:"stale"`
	Withheld  bool      `json:"withheld"`
	CreatedAt time.Time `json:"created_at"`
	URL       string    `json:"url"`
	Body      string    `json:"body"`
	Diff      string    `json:"diff"`
}

type wikiSuggestionsSwitchInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Enabled bool   `json:"enabled" jsonschema:"true deja que quien lee la wiki y no la edita sugiera cambios"`
}

func (w wikiSuggestion) author() person { return person{Handle: w.By, Kind: w.ByKind} }

func registerWikiSuggestions(srv *mcp.Server, s *session) {
	addCreate(srv, "wiki_suggest", "Sugerir un cambio en la wiki", "Para una wiki que no puedes editar: propone un cambio (page y base_rev de wiki_read) o una página nueva, si el proyecto lo admite. No se publica hasta que quien mantiene lo acepte. Pide project.comment.", s.wikiSuggest)
	add(srv, "wiki_suggestion_resolve", "Aceptar o rechazar una sugerencia", "Para quien mantiene: acepta la sugerencia (queda como versión nueva firmada por quien sugirió) o la rechaza con motivo. Pide project.land. Solo si te lo pidieron.", false, s.wikiResolve)
	add(srv, "wiki_suggestions", "Sugerencias a la wiki", "Las sugerencias que puedes ver (las tuyas, o todas si mantienes); con number, una con su texto y la diferencia.", true, s.wikiSuggestionsRead)
	add(srv, "set_wiki_suggestions", "Encender o apagar las sugerencias de la wiki", "Deja que quien lee la wiki y no la edita sugiera cambios, o lo apaga. Pide los ajustes del proyecto; un agente solo puede apagarlo. Solo si te lo pidieron.", false, s.setWikiSuggestions)
}

func (s *session) setWikiSuggestions(ctx context.Context, in wikiSuggestionsSwitchInput) (string, error) {
	base, err := wikiBase(in.Project)
	if err != nil {
		return "", err
	}
	if err := s.call(ctx, http.MethodPut, base+"/settings", map[string]any{"suggestions": in.Enabled}, nil); err != nil {
		return "", err
	}
	if in.Enabled {
		return s.dice("La wiki admite sugerencias de quien la lee y no la edita."), nil
	}
	return s.dice("La wiki ya no admite sugerencias."), nil
}

func wikiSuggestionsPath(project string) (string, error) {
	base, err := wikiBase(project)
	if err != nil {
		return "", err
	}
	return base + "/suggestions", nil
}

func (s *session) wikiSuggest(ctx context.Context, in wikiSuggestInput) (string, error) {
	path, err := wikiSuggestionsPath(in.Project)
	if err != nil {
		return "", err
	}
	page := strings.TrimSpace(in.Page)
	if page != "" && in.BaseRev <= 0 {
		return "", errors.New("para proponer un cambio di en base_rev el rev que dio wiki_read")
	}
	if page == "" && strings.TrimSpace(in.Title) == "" {
		return "", errors.New("una página nueva necesita title")
	}
	if strings.TrimSpace(in.Body) == "" {
		return "", errors.New("falta body, el texto que propones")
	}
	var out wikiSuggestion
	body := map[string]any{"page": page, "base_rev": in.BaseRev, "title": in.Title, "body": in.Body, "note": in.Note}
	if err := s.post(ctx, path, body, &out); err != nil {
		return "", err
	}
	return "Sugerencia " + strconv.Itoa(out.Number) + " enviada: la mirará quien mantiene el proyecto. " + out.URL +
		"\nRetirarla borra su texto y lo hace una persona: si sobra, díselo a quien responde por ti.", nil
}

func (s *session) wikiSuggestionsRead(ctx context.Context, in wikiSuggestionsInput) (string, error) {
	path, err := wikiSuggestionsPath(in.Project)
	if err != nil {
		return "", err
	}
	if in.Number > 0 {
		return s.wikiSuggestionOne(ctx, in, path)
	}
	if v := strings.TrimSpace(in.State); v != "" {
		path += "?state=" + url.QueryEscape(v)
	}
	var list page[wikiSuggestion]
	if err := s.get(ctx, withCursor(path, in.Cursor), &list); err != nil {
		return "", err
	}
	if len(list.Data) == 0 {
		return "No hay sugerencias que puedas ver en " + in.Project + ".", nil
	}
	t := newText(ctx, in.textInput)
	t.line("Sugerencias a la wiki de %s (number: estado, quién, qué):", in.Project)
	t.open()
	for _, v := range list.Data {
		what := "cambio en " + t.path(v.Page)
		if v.New {
			what = "página nueva"
		}
		if v.Withheld {
			what = "sobre una página que ya no está a la vista"
		}
		t.line("- %d: %s, %s el %s, %s: %s", v.Number, enclaro.F(v.State), t.who(v.author()), day(v.CreatedAt), what, t.inline(v.Title, 160))
	}
	t.close()
	list.more(t)
	return t.finish(), nil
}

func (s *session) wikiSuggestionOne(ctx context.Context, in wikiSuggestionsInput, path string) (string, error) {
	var v wikiSuggestion
	if err := s.get(ctx, path+"/"+strconv.Itoa(in.Number), &v); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if project, _, ok := strings.Cut(v.URL, "/wiki/"); ok {
		t.inProject(project + "/wiki/sugerencia")
	}
	t.line("Sugerencia %d de %s, %s. Versión vigente de la página (base_rev para aceptar): %d. %s", v.Number, in.Project, enclaro.F(v.State), v.Rev, v.URL)
	if v.Stale {
		t.line("La página cambió después: aceptar pide overwrite.")
	}
	if v.Withheld {
		t.line("Su página ya no está a la vista: no se da su texto.")
		return t.finish(), nil
	}
	t.open()
	if v.Page != "" {
		t.line("Página: %s", t.path(v.Page))
	}
	t.line("Título propuesto: %s", t.inline(v.Title, 200))
	t.line("De %s el %s", t.who(v.author()), day(v.CreatedAt))
	if v.Note != "" {
		t.line("Por qué: %s", t.inline(v.Note, 240))
	}
	if v.Reason != "" {
		t.line("Motivo del rechazo: %s", t.inline(v.Reason, 500))
	}
	switch {
	case v.Diff != "":
		t.line("Diferencia con la página de ahora:")
		t.code(v.Diff, wikiChunk)
	case v.Body != "":
		t.line("Texto (igual al de la página):")
		t.markdown(v.Body, wikiChunk)
	}
	t.close()
	return t.finish(), nil
}

func (s *session) wikiResolve(ctx context.Context, in wikiResolveInput) (string, error) {
	path, err := wikiSuggestionsPath(in.Project)
	if err != nil {
		return "", err
	}
	if in.Number <= 0 {
		return "", errors.New("di en number la sugerencia")
	}
	path += "/" + strconv.Itoa(in.Number)
	if in.Accept {
		var out struct {
			URL string `json:"url"`
		}
		if err := s.call(ctx, http.MethodPost, path+"/accept", map[string]any{"base_rev": in.BaseRev, "overwrite": in.Overwrite}, &out); err != nil {
			return "", err
		}
		return s.dice("Aceptada: ya es la versión de la página. ") + out.URL, nil
	}
	if strings.TrimSpace(in.Reason) == "" {
		return "", errors.New("para rechazar di en reason el motivo (o accept=true para aceptarla)")
	}
	if err := s.call(ctx, http.MethodPost, path+"/reject", map[string]any{"reason": in.Reason}, nil); err != nil {
		return "", err
	}
	return s.dice("Rechazada."), nil
}
