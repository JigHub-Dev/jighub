package web

// El «no está» de un archivo o una carpeta: dice qué fue de la ruta (internal/rutaperdida) y lleva a donde se puede seguir.

import (
	"context"
	"net/http"
	"strings"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/rutaperdida"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
)

// lostBudget es lo que un «no está» gasta en averiguar qué fue de la ruta.
const lostBudget = 3 * time.Second

func (s *Server) lostPath(ctx context.Context, w http.ResponseWriter, r *http.Request, p store.Project, l vbase.CodeLinks, tx uint64, rel string, dir bool) {
	head := textos.ProyectoVariosNoExisteArchivo.T(ctx, tx)
	detail := textos.ProyectoVariosNoExisteArchivoMira.T(ctx)
	if dir {
		head = textos.ProyectoVariosNoExisteCarpeta.T(ctx, tx)
		detail = textos.ProyectoVariosNoExisteCarpetaMira.T(ctx)
	}
	var found rutaperdida.Found
	cctx, cancel := context.WithTimeout(ctx, lostBudget)
	defer cancel()
	// El índice de rutas es el de principal; otro tronco (ya puesto en ctx) se lee del `log` de jig.
	if l.Trunk != "" || s.ensurePaths(cctx, p, tx) {
		found = s.whatBecameOf(cctx, p, l.Trunk, rel, tx)
	}
	if say := found.ExplainIn(ctx); say != "" {
		detail = say
	}
	vm := s.errorVM(r, http.StatusNotFound, head, detail, "")
	vm.Links = lostLinks(ctx, l, rel, dir, found)
	s.renderError(w, r, vm)
}

// whatBecameOf es qué fue de la ruta en @tx de trunk («» es principal, y entonces el índice de rutas ya llega hasta él).
func (s *Server) whatBecameOf(ctx context.Context, p store.Project, trunk, rel string, tx uint64) rutaperdida.Found {
	src := rutaperdida.Source{Q: s.q, Diff: func(ctx context.Context, tx uint64) (jigd.Diff, error) {
		return s.jd.DiffStat(ctx, p.JigdProject, tx)
	}}
	if s.pool != nil {
		src.DB = s.pool
	}
	if trunk != "" {
		src.Log = func(ctx context.Context, q jigd.LogQuery) (jigd.LogPage, error) {
			return s.jd.LogQuery(ctx, p.JigdProject, q)
		}
	}
	return rutaperdida.Find(ctx, src, p.ID, rel, tx)
}

// lostLinks son las salidas de un «no está»: donde está ahora, como estaba, el cambio que lo quitó, los parecidos y la historia.
func lostLinks(ctx context.Context, l vbase.CodeLinks, rel string, dir bool, f rutaperdida.Found) []vbase.ErrLink {
	open := func(in vbase.CodeLinks, p string) string {
		if dir {
			return in.Tree(p)
		}
		return in.File(p)
	}
	var out []vbase.ErrLink
	if f.MovedTo != "" {
		out = append(out, vbase.ErrLink{Label: textos.ProyectoVariosIrA.T(ctx, f.MovedTo), Href: open(l, f.MovedTo)})
	}
	if f.RemovedIn > 1 {
		before := vbase.CodeLinks{Base: l.Base, Trunk: l.Trunk, Tx: f.RemovedIn - 1}
		out = append(out, vbase.ErrLink{Label: textos.ProyectoVariosVerComoEstaba.T(ctx, vbase.At(before.Tx)), Href: open(before, rel)},
			vbase.ErrLink{Label: textos.ProyectoVariosVerElCambio.T(ctx, vbase.At(f.RemovedIn)), Href: changeHref(l, f.RemovedIn)})
	}
	if f.AddedIn > 0 {
		out = append(out, vbase.ErrLink{Label: textos.ProyectoVariosVerloEn.T(ctx, vbase.At(f.AddedIn)), Href: open(vbase.CodeLinks{Base: l.Base, Trunk: l.Trunk, Tx: f.AddedIn}, rel)})
	}
	for _, p := range f.Similar {
		out = append(out, vbase.ErrLink{Label: p, Href: l.File(p)})
	}
	return append(out, vbase.ErrLink{Label: textos.ProyectoVariosHistoriaRuta.T(ctx), Href: l.History(rel)})
}

// changeHref es el enlace a un cambio del tronco que se mira (ProjectRef.TxHref).
func changeHref(l vbase.CodeLinks, tx uint64) string {
	if l.Trunk == "" {
		return vbase.TxHref(l.Base, tx)
	}
	return ui.TrunkChangeHref(l.Base, l.Trunk, tx)
}

// lostRaw es el «no está» de /crudo para quien abre el enlace en el navegador; una imagen o un programa reciben el 404 corto de
// siempre. ctx es el de codeRefOf y quien llama ya comprobó que el proyecto se ve. false: no respondió.
func (s *Server) lostRaw(ctx context.Context, w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User, tx uint64, rel string) bool {
	if !strings.Contains(r.Header.Get("Accept"), "text/html") {
		return false
	}
	if _, err := s.catMemo(ctx, ref.Project, tx, rel); !jigd.IsNotFound(err) {
		return false
	}
	pg, err := s.projectPage(ctx, ref, u, "codigo", textos.ComunCodigo.T(ctx))
	if err != nil || tx == 0 || tx > pg.Status.Tip {
		return false
	}
	l := vbase.CodeLinks{Base: ref.Base(), Trunk: ref.Trunk, Tx: tx, AtTip: tx == pg.Status.Tip}
	s.visitorTurn(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.lostPath(ctx, w, r, ref.Project, l, tx, rel, false)
	}))(w, r)
	return true
}
