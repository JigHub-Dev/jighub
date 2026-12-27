package pathwatch

// «Quién la usa» en el aviso de una función (docs/diseno/AVISOS-DE-CODIGO.md). Es la búsqueda de usos entre proyectos hecha con
// el permiso de quien recibe el aviso: solo nombra proyectos que esa persona lee, y los apunta en el detalle para que el aviso
// deje de enseñarse (y de enviarse) a quien después no pueda leerlos.

import (
	"context"
	"encoding/json"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/usos"
)

const (
	usesPerPass  = 5 // búsquedas de usos por cuenta y pasada; los avisos de más enlazan sin la lista
	usesProjects = 5 // proyectos y archivos por proyecto que se nombran
	usesFiles    = 3
	usesWall     = 20 * time.Second
)

// usedBy es el texto de quién usa lo seguido, en el idioma de quien lo recibe, y el detalle del aviso. Un fallo no quita el
// aviso: sale sin la lista y lo dice.
func (s *CodeService) usedBy(ctx context.Context, user uuid.UUID, p store.Project, w codeWatch, got passed) (string, []byte) {
	none := []byte("{}")
	u, err := s.q.GetUser(ctx, user)
	if err != nil {
		return textos.OrgBUsosNoPude.T(idioma.Con(ctx, "")), none
	}
	say := idioma.Con(ctx, u.Language)
	unknown := textos.OrgBUsosNoPude.T(say)
	// Donde está ahora; si se perdió en esta pasada, como era antes.
	in := usos.Query{Project: p, Name: w.Symbol, Path: got.at.Path, Line: got.at.From}
	switch {
	case got.lostHere:
		in.Path, in.Line, in.Tx = w.Path, w.From, uint64(w.Tx)
	case w.Lost:
		return textos.OrgBUsosPerdida.T(say), none
	}
	bounded, cancel := context.WithTimeout(authz.WithoutOrigin(authz.WithSession(ctx, nil)), usesWall)
	defer cancel()
	res, err := usos.Search{Authz: authz.New(s.q), Q: s.q, DB: s.pool, JD: s.src}.Find(bounded, authz.ActorOf(u), in)
	if err != nil {
		slog.Warn("avisos de código: no se pudo mirar quién usa algo", "proyecto", p.ID, "error", err)
		return unknown, none
	}
	if res.Note != "" {
		return res.Note, none
	}
	var named []string
	var ids []uuid.UUID
	more := res.Next != ""
	for _, used := range res.Projects {
		if len(named) >= usesProjects {
			more = true
			break
		}
		org, err := s.q.GetOrgBySlug(ctx, used.Org)
		if err != nil {
			more = true
			continue
		}
		other, err := s.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: used.Slug})
		if err != nil {
			more = true
			continue
		}
		var files []string
		for _, f := range used.Files[:min(len(used.Files), usesFiles)] {
			files = append(files, f.Path)
		}
		list := strings.Join(files, ", ")
		if rest := len(used.Files) - len(files) + used.More; rest > 0 {
			list += textos.OrgBUsosYMas.T(say, strconv.Itoa(rest))
		}
		named, ids = append(named, used.Org+"/"+used.Slug+" ("+list+")"), append(ids, other.ID)
	}
	return usesTextIn(say, named, more), usesDetail(ids)
}

// usesText es usesTextIn en español.
func usesText(named []string, more bool) string {
	return usesTextIn(idioma.Con(context.Background(), string(idioma.ES)), named, more)
}

func usesTextIn(ctx context.Context, named []string, more bool) string {
	switch {
	case len(named) == 0 && more:
		return textos.OrgBUsosNoMireTodos.T(ctx)
	case len(named) == 0:
		return textos.OrgBUsosNinguno.T(ctx)
	}
	out := textos.OrgBUsosLaUsan.T(ctx, strings.Join(named, "; "))
	if more {
		out += " " + textos.OrgBUsosPuedeMas.T(ctx)
	}
	return out
}

// usesDetail apunta los proyectos nombrados (notify.Reader.Shows).
func usesDetail(ids []uuid.UUID) []byte {
	if len(ids) == 0 {
		return []byte("{}")
	}
	out, err := json.Marshal(map[string]any{"proyectos": ids})
	if err != nil {
		return []byte("{}")
	}
	return out
}
