package mcpsrv

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// search_changes: los motivos de los cambios de todos los proyectos que el TOKEN alcanza. Es GET /api/v1/search/changes; aquí
// solo se pasa a texto corto. Agente, motivo y tarea son texto ajeno.

const changeLine = 300 // caracteres de un motivo

type searchChangesInput struct {
	Query string `json:"query" jsonschema:"palabras o \"frases\" del motivo, la tarea o las notas y -palabra; filtros org:, proyecto:organización/nombre, agente:, -agente:, persona:, -persona:, tarea:, tipo:cambio|reversión|importación, desde:AAAA-MM-DD, hasta:AAAA-MM-DD y antes:@N (con proyecto:)"`
	After string `json:"after,omitempty" jsonschema:"para seguir con los proyectos que faltan: el valor que dio la respuesta anterior"`
	textInput
}

type changesResult struct {
	Projects []struct {
		Org     string `json:"org"`
		Project string `json:"project"`
		Changes []struct {
			Tx        uint64     `json:"tx"`
			Kind      string     `json:"kind"`
			Agent     string     `json:"agent"`
			Motive    string     `json:"motive"`
			Task      string     `json:"task"`
			CreatedAt *time.Time `json:"created_at"`
			InNotes   bool       `json:"in_notes"`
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
			t.line("@%d%s%s %s: %s", c.Tx, date, kind, t.path(c.Agent), clip(t.path(c.Motive), changeLine))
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
	return t.finish(), nil
}
