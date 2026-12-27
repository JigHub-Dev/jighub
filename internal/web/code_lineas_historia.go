package web

import (
	"bytes"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"jighub/internal/blame"
	"jighub/internal/claves"
	"jighub/internal/highlight"
	"jighub/internal/histlineas"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// `/{org}/{proj}/historia-lineas/[@N/]ruta?l=10-30`: por qué cambios pasó ese tramo del archivo, con su motivo y su trozo de diff
// (docs/diseno/HISTORIA-DE-LINEAS.md). Solo lectura, con los permisos de ver el código; las claves reconocidas salen tapadas.

const (
	// lineHistoryMemory: el archivo del que se parte, su resaltado y los diffs que se van mirando, de uno en uno.
	lineHistoryMemory = 32 << 20
	// lineHistoryShown son las líneas actuales del tramo que se pintan arriba; el resto se ve en el archivo.
	lineHistoryShown = 60
)

func stepMotive(r *vcodigo.LineStepRow) *string { return &r.Motive }

func (s *Server) codeLineHistory(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx, ref, cr, ok := s.codeRefOf(w, r, ref, r.PathValue("path"))
	if !ok {
		return
	}
	rel, err := cleanPath(cr.Rest)
	if err != nil || rel == "" {
		s.notFound(w, r)
		return
	}
	pg, err := s.projectPage(ctx, ref, u, "codigo", textos.RevisionAgentesLineasTitulo.T(ctx))
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	rf, ok := s.resolveRef(w, r, *pg.Status, cr.Tx, cr.HasRef)
	if !ok {
		return
	}
	p := ref.Project
	l := vbase.CodeLinks{Base: ref.Base(), Trunk: ref.Trunk, Tx: rf.Tx, AtTip: rf.AtTip}
	info, err := s.catMemo(ctx, p, rf.Tx, rel)
	if err != nil {
		if jigd.IsNotFound(err) {
			s.lostPath(ctx, w, r, p, l, rf.Tx, rel, false) // ruta_perdida.go
			return
		}
		s.jigdFail(w, r, err)
		return
	}
	vm := vcodigo.LineHistoryVM{Page: pg, L: l, Path: rel, Form: r.URL.Query().Get("l")}
	vm.Title = textos.RevisionAgentesLineasTituloDe.T(ctx, rel) + " · " + p.Name
	crumbs := s.pathCrumbs(l, rel, true)
	crumbs[len(crumbs)-1].Href = l.File(rel)
	vm.Crumbs = append(append(vm.Crumbs, crumbs...), vbase.Crumb{Label: textos.RevisionAgentesLineasMiga.T(ctx)})
	ask := func(status int, why string) {
		vm.Ask = why
		s.render(w, r, status, vcodigo.LineHistoryPage(vm))
	}
	if info.Kind == "dir" || info.Kind == "symlink" || info.Kind == "link" || info.Target != "" || info.Size > histlineas.MaxFile {
		ask(http.StatusOK, textos.RevisionAgentesLineasSoloTexto.T(ctx))
		return
	}
	if strings.TrimSpace(vm.Form) == "" {
		ask(http.StatusOK, textos.RevisionAgentesLineasEscribe.T(ctx))
		return
	}
	from, to, err := histlineas.ParseSpan(vm.Form)
	if err != nil || to-from+1 > histlineas.MaxLines {
		ask(http.StatusBadRequest, textos.RevisionAgentesLineasTramo.T(ctx, histlineas.MaxLines))
		return
	}
	release, ok := histlineas.Gate.Acquire(ctx)
	if !ok {
		w.Header().Set("Retry-After", "5")
		s.fail(w, r, http.StatusServiceUnavailable, textos.RevisionAgentesLineasDemasiadas.T(ctx), textos.RevisionAgentesLineasRecarga.T(ctx))
		return
	}
	defer release()
	data, _, err := s.readMemo(ctx, p, rf.Tx, rel, histlineas.MaxFile, info.Hash, info.Size)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if !utf8.Valid(data) || bytes.IndexByte(data[:min(len(data), 8192)], 0) >= 0 {
		ask(http.StatusOK, textos.RevisionAgentesLineasBinario.T(ctx))
		return
	}
	// Como la cita de líneas: el mismo corte que la vista (comparten el resaltado) y las claves tapadas sobre el texto entero.
	if cut := lineCut(data, maxViewLines+1); cut < len(data) {
		data = data[:cut]
	}
	text := highlight.Normalize(data)
	masked, ok := claves.RedactFile(text)
	if !ok {
		ask(http.StatusOK, textos.RevisionAgentesLineasClaves.T(ctx))
		return
	}
	hash := info.Hash
	if masked != text {
		data, hash = []byte(masked+"\n"), hash+":tapado"
	}
	raw := strings.Split(masked, "\n")
	if len(data) == 0 || from > len(raw) {
		ask(http.StatusBadRequest, textos.RevisionAgentesLineasTiene.T(ctx, histlineas.CountLines(data)))
		return
	}
	to = min(to, len(raw))
	vm.From, vm.To = from, to
	shown := min(to, from+lineHistoryShown-1)
	vm.Now, vm.NowMore = quoteRows(raw, s.highlighted(ctx, hash, rel, data).Lines, from, shown), to-shown

	res, err := histlineas.Walk(ctx, histlineas.SavedWalk(ctx, s.q, s.jd, p), p.JigdProject, histlineas.Point{Tx: rf.Tx, Path: rel, From: from, To: to})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm.Ran, vm.Note = true, res.WhyCtx(ctx)
	for _, step := range res.Steps {
		vm.Steps = append(vm.Steps, vcodigo.LineStepRow{Step: step, Motive: step.Record.ListedMotive(), State: pg.Status.StateOfCtx(ctx, step.Record)})
	}
	s.titleMotives(ctx, p.ID, motiveFields(vm.Steps, stepMotive)...)
	if len(vm.Steps) > 0 { // sin la lista no se marca nada
		if ignored, err := blame.ReadIgnored(ctx, s.jd, p.JigdProject, 0); err != nil {
			s.logErr(r, err)
		} else {
			for i := range vm.Steps {
				vm.Steps[i].FormatOnly = ignored[vm.Steps[i].Record.Tx]
			}
		}
	}
	if n := res.Next; n != nil {
		vm.Next = vbase.CodeLinks{Base: l.Base, Trunk: l.Trunk, Tx: n.Tx}.LineHistory(n.Path) + "?l=" + strconv.Itoa(n.From) + "-" + strconv.Itoa(n.To)
	}
	w.Header().Set("Cache-Control", "private, no-store")
	vm.MotiveRefs = s.conv.Autolinks(ctx, p.ID)
	s.render(w, r, http.StatusOK, vcodigo.LineHistoryPage(vm))
}
