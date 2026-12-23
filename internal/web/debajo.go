package web

// «Qué cambió debajo» en la web (internal/debajo): `/{org}/{proj}/debajo`, lo que entró desde un @N en unas rutas, o desde que
// se hizo una propuesta en sus archivos y líneas; y la señal de la propuesta y de «Me toca revisar». Solo principal.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"jighub/internal/debajo"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/sobrecarga"
	"jighub/internal/store"
)

const (
	// maxUnderPaths son las rutas que se pueden escribir en la página.
	maxUnderPaths = 50
	// signalDiffs son los diffs que puede pedir la señal de una propuesta: es un aviso, no una respuesta completa.
	signalDiffs = 30
	signalTTL   = 10 * time.Minute
)

// UnderVM es la página de lo que cambió debajo.
type UnderVM struct {
	Page
	L     codeLinks
	Since string // lo escrito en «desde»
	Paths string // una ruta por línea
	// Prop: la pregunta sale de esa propuesta (0: de lo escrito).
	Prop      int
	PropHref  string
	PropTitle string
	Under     *debajo.Under
	Why       string // por qué no se pudo mirar
	Pending   bool
}

func underHref(base string, since uint64, paths ...string) string {
	q := url.Values{}
	if since > 0 {
		q.Set("desde", strconv.FormatUint(since, 10))
	}
	for _, p := range paths {
		if p != "" {
			q.Add("ruta", p)
		}
	}
	if len(q) == 0 {
		return base + "/debajo"
	}
	return base + "/debajo?" + q.Encode()
}

func underPropHref(base string, n int) string { return base + "/debajo?propuesta=" + strconv.Itoa(n) }

// underDir es la ruta tal como se escribe en la página: una carpeta, con «/».
func underDir(rel string, dir bool) string {
	if rel != "" && dir {
		return rel + "/"
	}
	return rel
}

// underTrigger: en la propuesta se pide al cargar; en la cola, al ver la fila.
func underTrigger(short bool) string {
	if short {
		return "revealed"
	}
	return "load"
}

// underSlotURL es el trozo con la señal de la propuesta n.
func underSlotURL(base string, n int, short bool) string {
	u := base + "/propuestas/" + strconv.Itoa(n) + "/debajo"
	if short {
		u += "?corto=1"
	}
	return u
}

func webCleanPath(p string) (string, bool) {
	rel, err := cleanPath(p)
	return rel, err == nil
}

func (s *Server) underLooker(p store.Project) debajo.Looker {
	return debajo.Looker{Index: s.q, Project: p.ID, Slug: p.Slug, Diff: func(ctx context.Context, tx uint64, path string) (jigd.Diff, error) {
		return s.jd.DiffTx(ctx, p.JigdProject, tx, path)
	}}
}

func (s *Server) codeUnder(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	pg, err := s.projectPage(ctx, ref, u, "codigo", "Qué cambió debajo")
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	p := ref.Project
	q := r.URL.Query()
	vm := UnderVM{Page: pg, L: codeLinks{Base: ref.Base(), AtTip: true}, Since: strings.TrimSpace(q.Get("desde"))}
	vm.Title = "Qué cambió debajo · " + p.Name
	vm.Crumbs = append(vm.Crumbs, Crumb{Label: "qué cambió debajo"})
	var lines []string
	for _, v := range q["ruta"] {
		for _, line := range strings.Split(v, "\n") {
			if line = strings.TrimSpace(line); line != "" {
				lines = append(lines, line)
			}
		}
	}
	vm.Paths = strings.Join(lines, "\n")
	show := func() { s.render(w, r, http.StatusOK, underPageView(vm)) }
	if pg.Status == nil {
		vm.Why = "Este proyecto no tiene ahora tronco que mirar."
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
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer la propuesta", err.Error())
			return
		}
		vm.Prop, vm.PropTitle, vm.PropHref = n, pr.Title, ref.Base()+"/propuestas/"+strconv.Itoa(n)
		var ok bool
		if watch, ok, err = s.props.UnderWatch(ctx, pr); err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer la propuesta", err.Error())
			return
		}
		if !ok {
			vm.Why = "Esta propuesta no va a principal: aquí solo se mira principal."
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
			s.fail(w, r, http.StatusBadRequest, "Ese @N no vale", "Usa un número de cambio, por ejemplo @35.")
			return
		}
		if len(lines) > maxUnderPaths {
			s.fail(w, r, http.StatusBadRequest, "Son demasiadas rutas", "Se miran como mucho 50 en una pregunta.")
			return
		}
		watch = debajo.NewWatch(since)
		for _, line := range lines {
			if !watch.AddSpec(line, webCleanPath) {
				s.fail(w, r, http.StatusBadRequest, "Esa ruta no vale", "Escribe un archivo, una carpeta acabada en «/» o un archivo con líneas, como src/a.go:10-40.")
				return
			}
		}
		if len(lines) == 0 {
			watch.Prefixes = []string{""}
		}
	}
	if watch.Since > tip {
		s.fail(w, r, http.StatusBadRequest, "Ese @N todavía no existe", "La punta es "+at(tip)+".")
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
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer la historia", "Vuelve a intentarlo en unos segundos.")
		return
	}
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
	key := "debajo:" + jigKey(p) + ":" + pr.ID.String() + ":" + strconv.Itoa(pr.Rev) + ":" + strconv.FormatUint(res.Tip, 10)
	got, err := memo(s.cache, key, signalTTL, func() (debajo.Signal, error) {
		watch, ok, err := s.props.UnderWatch(ctx, pr)
		if err != nil || !ok || watch.Nothing() || watch.Since > res.Tip {
			return none, err
		}
		if !s.ensurePaths(ctx, p, res.Tip) {
			return none, errors.New("el índice de rutas va atrasado") // no se guarda un «no hay nada»
		}
		look := s.underLooker(p)
		look.Brake, look.MaxDiffs = sobrecarga.Code.Enter, signalDiffs
		out, err := look.Look(ctx, res.Tip, watch)
		return debajo.Summarize(out), err
	})
	return got, err == nil && got.Changes > 0
}

// propUnder es el trozo que piden la propuesta y «Me toca revisar» después de pintarse. Con ?corto=1, solo si hay cambios en
// las mismas líneas.
func (s *Server) propUnder(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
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
	s.render(w, r, http.StatusOK, underSignalView(underPropHref(ref.Base(), n), sig, short))
}

// underVerdictText dice en una frase lo que entró.
func underVerdictText(x debajo.Under) string {
	since := at(x.Since)
	switch x.Verdict {
	case "clear":
		return "No entró nada en lo que miras desde " + since + "."
	case "other_lines":
		return "Entraron cambios en esos archivos desde " + since + ", en otras líneas."
	case "near_lines":
		return "Entraron cambios pegados a esas líneas desde " + since + ": al unir suele chocar."
	case "same_lines":
		return "Entraron cambios en las mismas líneas desde " + since + "."
	case "unknown":
		return "No se pudo mirar todo lo que entró desde " + since + ": puede haber cambios en las mismas líneas."
	}
	return "Entraron cambios en lo que miras desde " + since + "."
}

// underLinesText marca un archivo según cuánto se acercó a las líneas miradas.
func underLinesText(lines string) string {
	switch lines {
	case debajo.LinesSame:
		return "mismas líneas"
	case debajo.LinesNear:
		return "líneas pegadas"
	case debajo.LinesApart:
		return "otras líneas"
	case debajo.LinesUnknown:
		return "líneas sin comprobar"
	}
	return ""
}

func underSignalText(sig debajo.Signal) string {
	if sig.Lines > 0 {
		return "Hay cambios debajo en las mismas líneas (" + plural(sig.Lines, "cambio", "cambios") + ")"
	}
	return "Cambió debajo desde que se propuso (" + plural(sig.Changes, "cambio", "cambios") + " en sus archivos)"
}
