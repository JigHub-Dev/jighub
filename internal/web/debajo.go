package web

// «Qué cambió debajo» en la web (internal/debajo): `/{org}/{proj}/debajo`, lo que entró desde un @N en unas rutas, o desde que
// se hizo una propuesta en sus archivos y líneas; y la señal de la propuesta. Solo principal.

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"jighub/internal/debajo"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/sobrecarga"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

const (
	// maxUnderPaths son las rutas que se pueden escribir en la página.
	maxUnderPaths = 50
	// signalDiffs son los diffs que puede pedir la señal de una propuesta: es un aviso, no una respuesta completa.
	signalDiffs = 30
	signalTTL   = 10 * time.Minute
)

func underPropHref(base string, n int) string { return base + "/debajo?propuesta=" + strconv.Itoa(n) }

func webCleanPath(p string) (string, bool) {
	rel, err := cleanPath(p)
	return rel, err == nil
}

func (s *Server) underLooker(p store.Project) debajo.Looker {
	return debajo.Looker{Index: s.q, Project: p.ID, Slug: p.Slug, Diff: func(ctx context.Context, tx uint64, path string) (jigd.Diff, error) {
		return s.jd.DiffTx(ctx, p.JigdProject, tx, path)
	}}
}

func (s *Server) codeUnder(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	pg, err := s.projectPage(ctx, ref, u, "codigo", textos.ProyectoAjustesDebTitulo.T(ctx))
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	p := ref.Project
	q := r.URL.Query()
	vm := vbase.UnderVM{Page: pg, L: vbase.CodeLinks{Base: ref.Base(), AtTip: true}, Since: strings.TrimSpace(q.Get("desde"))}
	vm.Title = textos.ProyectoAjustesDebTitulo.T(ctx) + " · " + p.Name
	vm.Crumbs = append(vm.Crumbs, vbase.Crumb{Label: textos.ProyectoAjustesDebMiga.T(ctx)})
	var lines []string
	for _, v := range q["ruta"] {
		for _, line := range strings.Split(v, "\n") {
			if line = strings.TrimSpace(line); line != "" {
				lines = append(lines, line)
			}
		}
	}
	vm.Paths = strings.Join(lines, "\n")
	show := func() { s.render(w, r, http.StatusOK, vbase.UnderPageView(vm)) }
	if pg.Status == nil {
		vm.Why = textos.ProyectoAjustesDebSinTronco.T(ctx)
		show()
		return
	}
	tip := pg.Status.Tip
	vm.L.Tx = tip
	var watch *debajo.Watch
	switch {
	case q.Get("propuesta") != "":
		n, err := strconv.Atoi(q.Get("propuesta"))
		if err != nil || n < 1 {
			s.notFound(w, r)
			return
		}
		pr, err := s.props.Get(ctx, p, n)
		if errors.Is(err, proposals.ErrNotFound) {
			s.notFound(w, r)
			return
		}
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, textos.ProyectoAjustesDebNoPropuesta.T(ctx), idioma.Mensaje(ctx, err))
			return
		}
		vm.Prop, vm.PropTitle, vm.PropHref = n, pr.Title, ref.Base()+"/propuestas/"+strconv.Itoa(n)
		var ok bool
		if watch, ok, err = s.props.UnderWatch(ctx, pr); err != nil {
			s.fail(w, r, http.StatusInternalServerError, textos.ProyectoAjustesDebNoPropuesta.T(ctx), idioma.Mensaje(ctx, err))
			return
		}
		if !ok {
			vm.Why = textos.ProyectoAjustesDebNoPrincipal.T(ctx)
			show()
			return
		}
		vm.Since = strconv.FormatUint(watch.Since, 10)
	case vm.Since == "":
		show() // el formulario, con las rutas que traiga
		return
	default:
		since, err := strconv.ParseUint(strings.TrimPrefix(vm.Since, "@"), 10, 63)
		if err != nil {
			s.fail(w, r, http.StatusBadRequest, textos.ProyectoAjustesDebNNoVale.T(ctx), textos.ProyectoAjustesDebUsaNumero.T(ctx))
			return
		}
		if len(lines) > maxUnderPaths {
			s.fail(w, r, http.StatusBadRequest, textos.ProyectoAjustesDebDemasiadasRutas.T(ctx), textos.ProyectoAjustesDebMax50.T(ctx))
			return
		}
		watch = debajo.NewWatch(since)
		for _, line := range lines {
			if !watch.AddSpec(line, webCleanPath) {
				s.fail(w, r, http.StatusBadRequest, textos.ProyectoAjustesDebRutaNoVale.T(ctx), textos.ProyectoAjustesDebEscribeRuta.T(ctx))
				return
			}
		}
		if len(lines) == 0 {
			watch.Prefixes = []string{""}
		}
	}
	if watch.Since > tip {
		s.fail(w, r, http.StatusBadRequest, textos.ProyectoAjustesDebNNoExiste.T(ctx), textos.ProyectoAjustesDebPunta.T(ctx, vbase.At(tip)))
		return
	}
	if !s.ensurePaths(ctx, p, tip) {
		vm.Pending = true
		show()
		return
	}
	// El puesto del freno de lo caro ya está tomado: la página está en codePages.
	out, err := s.underLooker(p).Look(ctx, tip, watch)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.ProyectoAjustesDebNoHistoria.T(ctx), textos.ProyectoAjustesDebReintenta.T(ctx))
		return
	}
	debajo.Firmar(ctx, s.q, p.ID, out.Changes)
	vm.Under = &out
	show()
}

// underSignal es lo que entró debajo de una propuesta abierta, en resumen. ok=false si no se pudo mirar: es un aviso y la
// página sale sin él. Se guarda por versión y punta.
func (s *Server) underSignal(ctx context.Context, p store.Project, pr proposals.Proposal) (debajo.Signal, bool) {
	var none debajo.Signal
	if pr.State != proposals.StateOpen || s.jd == nil || p.JigdUnlinkedName != nil {
		return none, false
	}
	res, err := s.jd.Log(ctx, p.JigdProject, 0, 0, 1)
	if err != nil || res.Tip <= pr.BaseTx {
		return none, false
	}
	key := "debajo:" + s.llave(ctx, p) + ":" + pr.ID.String() + ":" + strconv.Itoa(pr.Rev) + ":" + strconv.FormatUint(res.Tip, 10)
	got, err := memo(s.cache, key, signalTTL, func() (debajo.Signal, error) {
		watch, ok, err := s.props.UnderWatch(ctx, pr)
		if err != nil || !ok || watch.Nothing() || watch.Since > res.Tip {
			return none, err
		}
		if !s.ensurePaths(ctx, p, res.Tip) {
			return none, errors.New("el índice de rutas va atrasado") // no se guarda un «no hay nada» // idioma: no
		}
		look := s.underLooker(p)
		look.Brake, look.MaxDiffs = sobrecarga.Code.Enter, signalDiffs
		out, err := look.Look(ctx, res.Tip, watch)
		return debajo.Summarize(out), err
	})
	return got, err == nil && got.Changes > 0
}

// propUnder es el trozo que pide la propuesta después de pintarse. Con ?corto=1, solo si hay cambios en
// las mismas líneas.
func (s *Server) propUnder(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	n, ok := s.propNumber(r)
	if !ok || u == nil { // los diffs no los provoca una visita anónima
		w.WriteHeader(http.StatusNoContent)
		return
	}
	pr, err := s.props.Get(r.Context(), ref.Project, n)
	if err != nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	sig, ok := s.underSignal(r.Context(), ref.Project, pr)
	short := r.URL.Query().Get("corto") != ""
	if !ok || short && sig.Lines == 0 {
		w.WriteHeader(http.StatusOK) // vacío: quita el hueco
		return
	}
	s.render(w, r, http.StatusOK, vbase.UnderSignalView(underPropHref(ref.Base(), n), sig, short))
}
