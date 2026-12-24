package mcpsrv

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"

	"jighub/internal/declarado"
	"jighub/internal/firmado"
)

// search_changes: los motivos de los cambios de todos los proyectos que el TOKEN alcanza. Es GET /api/v1/search/changes; aquí
// solo se pasa a texto corto. Agente, motivo y tarea son texto ajeno.

const changeLine = 300 // caracteres de un motivo

type searchChangesInput struct {
	Query string `json:"query" jsonschema:"palabras, «frases» o -palabra; org:, proyecto:org/nombre, agente:, persona: (con - excluyen), tarea:, tipo:cambio|reversión|importación, desde:, hasta:, antes:@N (con proyecto:); lo que entró desde una fecha: desde:AAAA-MM-DD, con org: si quieres"`
	After string `json:"after,omitempty" jsonschema:"cursor de la respuesta anterior"`
	textInput
}

type changesResult struct {
	Projects []struct {
		Org     string `json:"org"`
		Project string `json:"project"`
		Changes []struct {
			Tx               uint64     `json:"tx"`
			Kind             string     `json:"kind"`
			Agent            string     `json:"agent"`
			Motive           string     `json:"motive"`
			Task             string     `json:"task"`
			CreatedAt        *time.Time `json:"created_at"`
			InNotes          bool       `json:"in_notes"`
			declarado.Campos            // solo en un cambio subido con jig
			firmado.Otros               // en lo unido desde una propuesta
		} `json:"changes"`
		Older uint64 `json:"older"`
	} `json:"projects"`
	Unsearched []struct {
		Org     string `json:"org"`
		Project string `json:"project"`
		Reason  string `json:"reason"`
	} `json:"unsearched"`
	Searched int    `json:"searched"`
	Matches  int    `json:"matches"`
	Stopped  string `json:"stopped"`
	Next     string `json:"next"`
	Hint     string `json:"hint"`
}

func (s *session) searchChanges(ctx context.Context, in searchChangesInput) (string, error) {
	query := strings.TrimSpace(in.Query)
	if query == "" {
		return "", errors.New("falta «query», lo que buscas")
	}
	q := url.Values{"q": {query}}
	if in.After != "" {
		q.Set("after", in.After)
	}
	var d changesResult
	if err := s.get(ctx, "/api/v1/search/changes?"+q.Encode(), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	older := false
	for _, p := range d.Projects {
		older = older || p.Older > 0
	}
	complete := d.Next == "" && d.Stopped == "" && len(d.Unsearched) == 0 && !older
	looked := "Se buscó en " + strconv.Itoa(d.Searched) + " proyecto(s)."
	switch {
	case d.Matches == 0 && complete:
		t.line("Sin coincidencias. %s", looked)
	case d.Matches == 0:
		t.line("Sin coincidencias en lo que se miró. %s", looked)
	default:
		t.line("%d cambio(s). %s", d.Matches, looked)
	}
	if d.Hint != "" {
		t.line("%s", t.inline(d.Hint, 400))
	}
	next := d.Next
	for i, p := range d.Projects {
		if i > 0 && t.b.Len() >= searchOutput {
			next = d.Projects[i-1].Org + "/" + d.Projects[i-1].Project
			t.line("\nPor el tamaño de la respuesta faltan por enseñar %d proyectos con coincidencias.", len(d.Projects)-i)
			break
		}
		name := p.Org + "/" + p.Project
		t.line("\n%s", name)
		t.open()
		for _, c := range p.Changes {
			date := ""
			if c.CreatedAt != nil {
				date = " " + c.CreatedAt.UTC().Format(time.DateOnly)
			}
			kind := ""
			switch c.Kind {
			case "revert":
				kind = " [reversión]"
			case "import":
				kind = " [importación]"
			}
			if c.InNotes {
				kind += " [coincide en las notas]"
			}
			kind += c.Marcas()
			t.line("@%d%s%s %s: %s", c.Tx, date, kind, t.path(c.Junto(c.Agent)), clip(t.path(c.Motive), changeLine))
		}
		t.close()
		if p.Older > 0 {
			t.line("(puede haber más antiguos: añade proyecto:%s antes:@%d)", name, p.Older)
		}
	}
	if len(d.Unsearched) > 0 {
		t.line("\nSin mirar:")
		for _, x := range d.Unsearched {
			t.line("- %s/%s: %s", x.Org, x.Project, x.Reason)
		}
	}
	if d.Stopped != "" {
		t.line("\nSe acabó el tiempo de esta búsqueda antes de llegar a todos los proyectos.")
	}
	if next != "" {
		t.line("\nQuedan proyectos: repite la misma búsqueda con after=%q.", next)
	}
	if in.After == "" {
		s.changeTalk(ctx, t, query)
	}
	return t.finish(), nil
}

// changeTalk añade lo dicho al revisar los @N, que no está en los motivos. Con filtros que la conversación no tiene (o si no
// se puede buscar) no se añade nada.
func (s *session) changeTalk(ctx context.Context, t *text, query string) {
	var d page[struct {
		Org       string    `json:"org"`
		Project   string    `json:"project"`
		Tx        uint64    `json:"tx"`
		Author    person    `json:"author"`
		Snippet   string    `json:"snippet"`
		CreatedAt time.Time `json:"created_at"`
	}]
	s.drop()
	if err := s.get(ctx, "/api/v1/search/change-comments?"+url.Values{"q": {query}, "limit": {"15"}}.Encode(), &d); err != nil || len(d.Data) == 0 {
		return
	}
	t.line("\nEn la conversación de revisión de algún cambio (se lee con get_review):")
	t.open()
	for _, x := range d.Data {
		t.line("%s/%s @%d, %s (%s): %s", x.Org, x.Project, x.Tx, t.who(x.Author), day(x.CreatedAt), t.inline(x.Snippet, 200))
	}
	t.close()
	if d.Next != "" {
		t.line("(hay más comentarios que coinciden: añade palabras o proyecto:)")
	}
}
