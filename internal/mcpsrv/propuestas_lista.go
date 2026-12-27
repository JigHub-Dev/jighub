package mcpsrv

// list_proposals: las propuestas de un proyecto (GET …/proposals), como `jh propuesta lista`. search_issues busca entre
// proyectos y no filtra por hito ni por ruta. Títulos y nombres son texto ajeno.

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type listProposalsInput struct {
	Project   string `json:"project" jsonschema:"org/proyecto"`
	State     string `json:"state,omitempty" jsonschema:"open (por defecto), draft, merged, closed o all"`
	Author    string `json:"author,omitempty" jsonschema:"solo las de esa cuenta (su nombre, sin arroba)"`
	Label     string `json:"label,omitempty" jsonschema:"solo las que tienen esa etiqueta"`
	Milestone string `json:"milestone,omitempty" jsonschema:"solo las de ese hito (su título)"`
	Query     string `json:"query,omitempty" jsonschema:"texto y filtros: is:sin-revisar|cambios-pedidos|aprobada|desactualizada|esperando|agente|persona, -etiqueta:, sin:hito, revisor:, asignado:, revisado-por:, participa:, ruta:, orden:antiguas|comentadas|actividad"`
	cursorInput
	textInput
}

func registerProposalList(srv *mcp.Server, s *session) {
	add(srv, "list_proposals", "Propuestas de un proyecto", "Propuestas de un proyecto con revisión y verificación. Para ver si algo ya está propuesto o qué falta revisar. Una, get_review; entre proyectos, search_issues.", true, s.listProposals)
}

// listProposalsPath arma la petición. Sin state la API deja las abiertas, también si query pide is:algo: ahí va all y
// decide el filtro.
func listProposalsPath(base string, in listProposalsInput) string {
	quoted := func(name, v string) string {
		v = strings.TrimSpace(strings.ReplaceAll(v, `"`, ""))
		if v == "" {
			return ""
		}
		return name + `:"` + v + `"`
	}
	query := strings.TrimSpace(in.Query)
	state := strings.TrimSpace(in.State)
	if state == "" {
		for _, word := range strings.Fields(strings.ToLower(query)) {
			if strings.HasPrefix(word, "is:") || strings.HasPrefix(word, "es:") {
				state = "all"
			}
		}
	}
	var words []string
	for _, w := range []string{query, quoted("etiqueta", in.Label), quoted("hito", in.Milestone)} {
		if w != "" {
			words = append(words, w)
		}
	}
	v := url.Values{}
	if state != "" {
		v.Set("state", state)
	}
	if a := strings.TrimPrefix(strings.TrimSpace(in.Author), "@"); a != "" {
		v.Set("author", a)
	}
	if len(words) > 0 {
		v.Set("q", strings.Join(words, " "))
	}
	path := base + "/proposals"
	if len(v) > 0 {
		path += "?" + v.Encode()
	}
	return withCursor(path, in.Cursor)
}

func (s *session) listProposals(ctx context.Context, in listProposalsInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var d page[struct {
		Number     int       `json:"number"`
		Title      string    `json:"title"`
		State      string    `json:"state"`
		Version    int       `json:"version"`
		Author     string    `json:"author"`
		AuthorKind string    `json:"author_kind"`
		Files      int       `json:"files"`
		Added      int       `json:"added"`
		Removed    int       `json:"removed"`
		MergedTx   uint64    `json:"merged_tx"`
		On         int       `json:"on"`
		Review     string    `json:"review"`
		Check      string    `json:"check"`
		AutoMerge  bool      `json:"auto_merge_pending"`
		UpdatedAt  time.Time `json:"updated_at"`
		Incomplete []string  `json:"incomplete"`
	}]
	if err := s.get(ctx, listProposalsPath(base, in), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(d.Data) == 0 {
		t.line("No hay propuestas que cumplan eso.")
		return t.finish(), nil
	}
	t.open()
	for _, p := range d.Data {
		who := t.inline(p.Author, 80)
		if p.AuthorKind == "agent" {
			who += " (agente)"
		}
		state := t.inline(enClaraF(p.State), 20)
		if p.MergedTx > 0 {
			state += " en @" + strconv.FormatUint(p.MergedTx, 10)
		}
		extra := propMarksText(p.Review, p.Check)
		if p.AutoMerge {
			extra += " · se une sola cuando pase la verificación"
		}
		if p.On > 0 {
			extra += " · encima de #" + strconv.Itoa(p.On)
		}
		if len(p.Incomplete) > 0 {
			extra += " · no se pudo leer " + t.inline(strings.Join(p.Incomplete, ", "), 100)
		}
		t.line("#%d %s · %s · versión %d · de: %s · %d archivos +%d -%d · %s%s", p.Number, t.inline(p.Title, 160), state, p.Version, who,
			p.Files, p.Added, p.Removed, day(p.UpdatedAt), extra)
	}
	t.close()
	d.more(t)
	return t.finish(), nil
}
