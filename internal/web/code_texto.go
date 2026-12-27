package web

import (
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"jighub/internal/codesearch"
	"jighub/internal/histtexto"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// `/{org}/{proj}/quien-puso/[@N]?q=texto&ruta=carpeta`: en qué cambios se añadió o se quitó un texto
// (docs/diseno/QUIEN-PUSO-UN-TEXTO.md). Solo lectura, con los permisos de ver el código; las claves reconocidas salen tapadas.

// textHistoryMemory: las páginas de diff que se van mirando, de una en una, y lo que se guarda de ellas.
const textHistoryMemory = 32 << 20

func textHitMotive(r *vcodigo.TextHitRow) *string { return &r.Motive }

func (s *Server) codeTextHistory(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx, ref, cr, ok := s.codeRefOf(w, r, ref, r.PathValue("path"))
	if !ok {
		return
	}
	query := r.URL.Query()
	raw := cr.Rest
	if query.Has("ruta") {
		raw = query.Get("ruta")
	}
	rel, err := cleanPath(strings.Trim(strings.TrimSpace(raw), "/"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	pg, err := s.projectPage(ctx, ref, u, "codigo", textos.CodigoVerBuscarEnHistoria.T(ctx))
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	rf, ok := s.resolveRef(w, r, *pg.Status, cr.Tx, cr.HasRef)
	if !ok {
		return
	}
	p := ref.Project
	vm := vcodigo.TextHistoryVM{Page: pg, L: vbase.CodeLinks{Base: ref.Base(), Trunk: ref.Trunk, Tx: rf.Tx, AtTip: rf.AtTip}, Q: query.Get("q"), Path: rel, Regex: query.Get("re") == "1",
		Agent: strings.TrimSpace(query.Get("agente")), Since: query.Get("desde"), Until: query.Get("hasta")}
	if block := query.Get("bloque"); strings.TrimSpace(block) != "" { // el cuadro de varias líneas manda sobre el de una
		vm.Q = strings.ReplaceAll(block, "\r\n", "\n")
	}
	vm.Title = textos.CodigoVerQuienTexto.T(ctx) + " · " + p.Name
	vm.Crumbs = append(vm.Crumbs, vbase.Crumb{Label: textos.CodigoVerCrumbHistoria.T(ctx), Href: vm.L.History(rel)}, vbase.Crumb{Label: textos.CodigoVerCrumbBuscarTexto.T(ctx)})
	ask := func(status int, why string) {
		vm.Ask = why
		s.render(w, r, status, vcodigo.TextHistoryPage(vm))
	}
	if vm.Q == "" {
		ask(http.StatusOK, textos.CodigoVerEscribeTexto.T(ctx))
		return
	}
	if err := histtexto.Check(vm.Q); err != nil {
		ask(http.StatusBadRequest, textos.CodigoVerLimiteTexto.T(ctx))
		return
	}
	var since, until time.Time
	if vm.Since != "" {
		if since, err = time.Parse(time.DateOnly, vm.Since); err != nil {
			ask(http.StatusBadRequest, textos.CodigoVerDesdeFecha.T(ctx))
			return
		}
	}
	if vm.Until != "" {
		if until, err = time.Parse(time.DateOnly, vm.Until); err != nil {
			ask(http.StatusBadRequest, textos.CodigoVerHastaFecha.T(ctx))
			return
		}
		until = until.AddDate(0, 0, 1)
	}
	var re *regexp.Regexp
	if vm.Regex {
		if re, err = histtexto.Regex(ctx, vm.Q); err != nil {
			var bad *codesearch.SyntaxError
			switch {
			case errors.As(err, &bad):
				reason, hint := bad.Explica(ctx)
				ask(http.StatusBadRequest, strings.TrimSpace(reason+" "+hint))
			case errors.Is(err, histtexto.ErrRegexLines):
				ask(http.StatusBadRequest, textos.CodigoVerRegexUnaLinea.T(ctx))
			case errors.Is(err, histtexto.ErrEmptyMatch):
				ask(http.StatusBadRequest, textos.CodigoVerRegexVacia.T(ctx))
			default:
				w.Header().Set("Retry-After", "10")
				s.fail(w, r, http.StatusServiceUnavailable, textos.CodigoVerDemasiadas.T(ctx), textos.CodigoVerRecarga.T(ctx))
			}
			return
		}
	}
	release, free := histtexto.Gate.Acquire(ctx)
	if !free {
		w.Header().Set("Retry-After", "10")
		s.fail(w, r, http.StatusServiceUnavailable, textos.CodigoVerDemasiadasHist.T(ctx), textos.CodigoVerRecargaUnaPorVez.T(ctx))
		return
	}
	defer release()
	q := histtexto.Query{Text: vm.Q, Path: rel, Tx: rf.Tx, Re: re, Agent: vm.Agent, Since: since, Until: until, Proposed: s.proposedBy(ctx, p, vm.Agent)}
	if rel != "" {
		info, err := s.catMemo(ctx, p, rf.Tx, rel)
		switch {
		case err == nil:
			q.File = info.Kind != "dir"
		case !jigd.IsNotFound(err): // lo que ya no está se busca igual: es lo normal cuando algo se quitó
			s.jigdFail(w, r, err)
			return
		}
	}
	res, err := histtexto.Walk(ctx, s.jd, p.JigdProject, q)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm.Ran, vm.Looked, vm.Note, vm.Unread, vm.MoreSkip = true, res.Looked, res.WhyText().T(ctx), res.Unread, res.UnreadMore
	for _, h := range res.Hits {
		vm.Hits = append(vm.Hits, vcodigo.TextHitRow{Hit: h, Motive: h.Record.ListedMotive(), State: pg.Status.StateOfCtx(ctx, h.Record)})
	}
	s.titleMotives(ctx, p.ID, motiveFields(vm.Hits, textHitMotive)...)
	if res.Stop == histtexto.StopMore {
		vm.Next = vbase.CodeLinks{Base: vm.L.Base, Trunk: vm.L.Trunk, Tx: res.NextTx}.TextHistory(vm.Q, res.NextPath)
		if vm.Regex {
			vm.Next += "&re=1"
		}
		for k, v := range map[string]string{"agente": vm.Agent, "desde": vm.Since, "hasta": vm.Until} {
			if v != "" {
				vm.Next += "&" + k + "=" + url.QueryEscape(v)
			}
		}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	vm.MotiveRefs = s.conv.Autolinks(ctx, p.ID)
	s.render(w, r, http.StatusOK, vcodigo.TextHistoryPage(vm))
}
