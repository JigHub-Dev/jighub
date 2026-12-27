package web

import (
	"bytes"
	"cmp"
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"jighub/internal/enlaceslineas"
	"jighub/internal/highlight"
	"jighub/internal/idioma"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// `/{org}/{proj}/hablan/@N/ruta?l=3-9`: las conversaciones abiertas que enlazan líneas de ese archivo y los comentarios sin
// resolver de sus diffs
// (internal/enlaceslineas; docs/diseno/CITAS-DE-CODIGO.md, «Desde el archivo»). La vista del archivo lo carga aparte, así no
// paga por ello quien no lo tiene. Solo títulos y enlaces, con los permisos de leer el proyecto.

var talkPages = map[string]struct {
	dir   string
	label idioma.Texto
}{
	enlaceslineas.Issue:      {"/issues/", textos.CodigoVerHablaIssue},
	enlaceslineas.Proposal:   {"/propuestas/", textos.CodigoVerHablaPropuesta},
	enlaceslineas.Discussion: {"/discusiones/", textos.CodigoVerHablaDiscusion},
	enlaceslineas.Change:     {"/cambio/", textos.CodigoVerHablaCambio},
}

// fileLines son las líneas de un archivo de texto en @tx, contadas como en su vista; false si no se puede seguir en él.
func (s *Server) fileLines(ctx context.Context, p store.Project, tx uint64, rel string) ([]string, bool) {
	info, err := s.catMemo(ctx, p, tx, rel)
	if err != nil || info.Kind == "dir" || info.Target != "" || info.Size > enlaceslineas.MaxFile {
		return nil, false
	}
	data, _, err := s.readMemo(ctx, p, tx, rel, enlaceslineas.MaxFile, info.Hash, info.Size)
	if err != nil || !utf8.Valid(data) || bytes.IndexByte(data[:min(len(data), 8192)], 0) >= 0 {
		return nil, false
	}
	return strings.Split(highlight.Normalize(data), "\n"), true
}

func (s *Server) codeTalks(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx, ref, cr, ok := s.codeRefOf(w, r, ref, r.PathValue("path"))
	if !ok {
		return
	}
	from, to := 0, 0
	if l := r.URL.Query().Get("l"); l != "" {
		if from, to, ok = quoteSpan(l); !ok {
			s.notFound(w, r)
			return
		}
	}
	rel, err := cleanPath(cr.Rest)
	if err != nil || rel == "" || !cr.HasRef || s.pool == nil {
		s.notFound(w, r)
		return
	}
	p := ref.Project
	st, err := s.loadStatus(ctx, p)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if cr.Tx > st.Tip {
		s.notFound(w, r)
		return
	}
	var former []string // sin autoría (binario, muy grande) se busca solo por el nombre de ahora
	if br, err := s.blameMemo(ctx, p, rel, cr.Tx); err == nil {
		former = br.RenamedFrom
	}
	talks, more, err := enlaceslineas.Find(rls.WithOrg(ctx, p.OrgID), s.pool, enlaceslineas.File{
		Project: p.ID, Org: ref.Org.Slug, Slug: p.Slug, Trunk: ref.Trunk, Path: rel, Former: former, Issues: !p.IssuesOff,
		Discussions: p.DiscussionsOn,
	})
	if err != nil {
		slog.ErrorContext(ctx, "no se pudo mirar quién habla de un archivo", "proyecto", p.Slug, "error", err)
		http.Error(w, textos.CodigoVerNoSePudoMirar.T(ctx), http.StatusInternalServerError)
		return
	}
	if len(talks) > 0 {
		held, release, err := tope.Heavy.Reserve(ctx, quoteMemory(enlaceslineas.MaxFile))
		if err != nil {
			s.jigdFail(w, r, err)
			return
		}
		defer release()
		ctx = held
		now, readable := s.fileLines(ctx, p, cr.Tx, rel)
		if readable {
			enlaceslineas.Locate(ctx, talks, cr.Tx, now, func(ctx context.Context, tx uint64, path string) ([]string, bool) {
				if tx > st.Tip {
					return nil, false
				}
				return s.fileLines(ctx, p, tx, cmp.Or(path, rel))
			})
		}
		talks = enlaceslineas.Near(talks, from, to)
	}
	vm := vcodigo.TalksVM{More: more}
	for _, t := range talks {
		page := talkPages[t.Kind]
		row := vcodigo.TalkRow{Href: ref.Base() + page.dir + strconv.Itoa(t.Number), Label: page.label.T(ctx) + strconv.Itoa(t.Number) + " " + t.Title,
			Author: t.Author, From: t.NowFrom, To: t.NowTo}
		if t.Thread != "" {
			row.Href += "#c-" + t.Thread
		}
		if t.Tx > 0 && t.Kind != enlaceslineas.Change {
			row.Cited = "@" + strconv.FormatUint(t.Tx, 10)
		}
		if t.Path != "" {
			row.Cited = strings.TrimSpace(row.Cited + " " + textos.CodigoVerComoRuta.T(ctx, t.Path))
		}
		switch {
		case t.NowFrom > 0:
			row.Where = vcodigo.LineQuoteVM{From: t.NowFrom, To: t.NowTo}.SpanIn(ctx)
			row.Anchor = "#L" + strconv.Itoa(t.NowFrom)
			if t.NowTo != t.NowFrom {
				row.Anchor += "-L" + strconv.Itoa(t.NowTo)
			}
		case t.Gone:
			row.Where = textos.CodigoVerLineasCambiadas.T(ctx)
		default:
			row.Where = textos.CodigoVerDeEntonces.T(ctx, vcodigo.LineQuoteVM{From: t.From, To: t.To}.SpanIn(ctx))
		}
		vm.Rows = append(vm.Rows, row)
	}
	w.Header().Set("Cache-Control", "private, no-store")
	s.render(w, r, http.StatusOK, vcodigo.FileTalks(vm))
}
