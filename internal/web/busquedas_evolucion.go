package web

// La evolución de una búsqueda guardada: una tabla y un dibujo por proyecto, la meta, la muestra hacia atrás y el CSV. El dibujo
// es SVG armado en el servidor, sin guiones (internal/searchwatch/evolucion.go, docs/diseno/BUSQUEDAS-GUARDADAS.md).

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/searchwatch"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

const (
	evolutionCharts = 20 // proyectos que se dibujan; todos van en el CSV
	evolutionRows   = 30 // puntos por tabla, los más nuevos
	evolutionZeros  = 20 // proyectos sin coincidencias que se nombran; los demás se cuentan
)

func (s *Server) savedSearchEvolution(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	e, ok := s.evolutionOf(w, r, u)
	if !ok {
		return
	}
	vm := vbase.EvolutionVM{ID: e.Search.ID.String(), Title: e.Search.Title(), Summary: e.SummaryIn(r.Context()), Sampleable: e.Sampleable, Sampling: e.Sampling,
		Page: s.liteUser(w, r, &u, "inicio", textos.CodigoBuscaEvolutionTitle.T(r.Context()), vbase.Crumb{Label: textos.ComunBuscar.T(r.Context()), Href: "/buscar"},
			vbase.Crumb{Label: textos.CodigoBuscaSaved.T(r.Context()), Href: "/ajustes/busquedas"}, vbase.Crumb{Label: textos.CodigoBuscaEvolution.T(r.Context())})}
	if e.Goal != nil {
		vm.Goal = strconv.Itoa(*e.Goal)
	}
	// Primero donde más queda.
	list := slices.Clone(e.Series)
	slices.SortStableFunc(list, func(a, b searchwatch.Series) int { return b.Last().Lines - a.Last().Lines })
	for _, x := range list {
		switch {
		case !slices.ContainsFunc(x.Points, func(c searchwatch.Count) bool { return c.Lines > 0 }):
			vm.Zero = append(vm.Zero, x.Project)
		case len(vm.Series) >= evolutionCharts:
			vm.More++
		default:
			vm.Series = append(vm.Series, evolutionSeriesOf(r.Context(), x, e.Goal))
		}
	}
	zeros := len(vm.Zero)
	vm.Zero = shortNames(vm.Zero, evolutionZeros)
	if zeros > evolutionZeros {
		vm.Zero[len(vm.Zero)-1] = textos.CodigoBuscaAndMore.T(r.Context(), zeros-evolutionZeros)
	}
	s.render(w, r, http.StatusOK, vbase.SavedSearchEvolutionView(vm))
}

// shortNames deja los n primeros y cuenta el resto en un último elemento.
func shortNames(list []string, n int) []string {
	if len(list) <= n {
		return list
	}
	return append(slices.Clip(list[:n]), "y "+strconv.Itoa(len(list)-n)+" más") // idioma: no
}

func evolutionSeriesOf(ctx context.Context, x searchwatch.Series, goal *int) vbase.EvolutionSeries {
	last := x.Last()
	now := textos.CodigoBuscaInFiles.T(ctx, textos.CodigoBuscaLines.T(ctx, last.Lines), textos.CodigoBuscaFiles.T(ctx, last.Files))
	if last.Partial {
		now = textos.CodigoBuscaAtLeast.T(ctx, now)
	}
	if seen := max(x.SeenTx, last.Tx); seen > 0 {
		now += textos.CodigoBuscaSeenUpTo.T(ctx, seen)
	}
	out := vbase.EvolutionSeries{Project: x.Project, Href: "/" + x.Project, Now: now, SVG: evolutionSVG(ctx, x, goal)}
	rows := slices.Clone(x.Points)
	slices.Reverse(rows)
	if len(rows) > evolutionRows {
		out.Older, rows = len(rows)-evolutionRows, rows[:evolutionRows]
	}
	out.Rows = rows
	return out
}

// evolutionSVG dibuja las líneas coincidentes a lo largo de los @N, en escalones: una cifra vale hasta que cambia.
func evolutionSVG(ctx context.Context, x searchwatch.Series, goal *int) string {
	if len(x.Points) == 0 {
		return ""
	}
	const (
		width, height = 640, 150
		left, right   = 48, 8
		top, bottom   = 10, 22
	)
	first, last := x.Points[0].Tx, max(x.SeenTx, x.Last().Tx)
	high := 1
	for _, c := range x.Points {
		high = max(high, c.Lines)
	}
	if goal != nil {
		high = max(high, *goal)
	}
	px := func(tx uint64) int {
		if last <= first {
			return width - right
		}
		return left + int(float64(width-left-right)*float64(tx-first)/float64(last-first))
	}
	py := func(n int) int { return top + int(float64(height-top-bottom)*(1-float64(n)/float64(high))) }

	var out, line strings.Builder
	fmt.Fprintf(&out, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" width="100%%" role="img" aria-label="%s">`, width, height,
		svgText(textos.CodigoBuscaMatchesIn.T(ctx, x.Project)+textos.CodigoBuscaFromTo.T(ctx,
			textos.CodigoBuscaAtChange.T(ctx, x.Points[0].Lines, first), textos.CodigoBuscaAtChange.T(ctx, x.Last().Lines, last))))
	fmt.Fprintf(&out, `<path d="M%d %dV%dH%d" fill="none" stroke="currentColor" stroke-opacity="0.3"></path>`, left, top, height-bottom, width-right)
	if goal != nil {
		fmt.Fprintf(&out, `<path d="M%d %dH%d" fill="none" stroke="currentColor" stroke-dasharray="4 4" stroke-opacity="0.6"><title>%s</title></path>`,
			left, py(*goal), width-right, svgText(textos.CodigoBuscaGoalTitle.T(ctx, *goal)))
	}
	for i, c := range x.Points {
		if i == 0 {
			fmt.Fprintf(&line, "M%d %d", px(c.Tx), py(c.Lines))
		} else {
			fmt.Fprintf(&line, "H%dV%d", px(c.Tx), py(c.Lines))
		}
	}
	fmt.Fprintf(&line, "H%d", px(last))
	fmt.Fprintf(&out, `<path d="%s" fill="none" stroke="currentColor" stroke-width="2"></path>`, line.String())
	for _, c := range x.Points {
		fmt.Fprintf(&out, `<circle cx="%d" cy="%d" r="3" fill="currentColor"><title>@%d: %d</title></circle>`, px(c.Tx), py(c.Lines), c.Tx, c.Lines)
	}
	text := func(tx, ty int, anchor, s string) {
		fmt.Fprintf(&out, `<text x="%d" y="%d" text-anchor="%s" font-size="11" fill="currentColor">%s</text>`, tx, ty, anchor, svgText(s)) // idioma: no
	}
	text(left-6, top+4, "end", strconv.Itoa(high))
	text(left-6, height-bottom+4, "end", "0")
	if last > first {
		text(left, height-6, "start", "@"+strconv.FormatUint(first, 10))
	}
	text(width-right, height-6, "end", "@"+strconv.FormatUint(last, 10))
	out.WriteString("</svg>")
	return out.String()
}

// evolutionOf lee la evolución de la búsqueda de la ruta; la de otro responde como una que no existe.
func (s *Server) evolutionOf(w http.ResponseWriter, r *http.Request, u store.User) (searchwatch.Evolution, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	var e searchwatch.Evolution
	if err != nil {
		err = searchwatch.ErrNotFound
	} else {
		e, err = s.searchWatches().Evolution(r.Context(), authz.ActorOf(u), u.ID, id)
	}
	if err != nil {
		s.evolutionFail(w, r, err)
		return e, false
	}
	return e, true
}

func (s *Server) evolutionFail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, searchwatch.ErrNotFound):
		s.fail(w, r, http.StatusNotFound, textos.CodigoBuscaNotFoundHead.T(r.Context()), searchwatch.Mensaje(r.Context(), searchwatch.ErrNotFound))
	case errors.Is(err, searchwatch.ErrGoal), errors.Is(err, searchwatch.ErrSampleScope), errors.Is(err, searchwatch.ErrSampleFrom):
		s.fail(w, r, http.StatusUnprocessableEntity, textos.CodigoBuscaNotPossible.T(r.Context()), searchwatch.Mensaje(r.Context(), err))
	case errors.Is(err, searchwatch.ErrSampling), errors.Is(err, searchwatch.ErrSampleOff), errors.Is(err, searchwatch.ErrSampleRegex):
		s.fail(w, r, http.StatusConflict, textos.CodigoBuscaNotPossible.T(r.Context()), searchwatch.Mensaje(r.Context(), err))
	default:
		s.logErr(r, err)
		s.fail(w, r, http.StatusServiceUnavailable, textos.CodigoBuscaNotCompleted.T(r.Context()), textos.CodigoBuscaRetryShortly.T(r.Context()))
	}
}

func (s *Server) savedSearchCSV(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	e, ok := s.evolutionOf(w, r, u)
	if !ok {
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/csv; charset=utf-8")
	h.Set("Content-Disposition", `attachment; filename="busqueda-`+e.Search.ID.String()+`.csv"`) // idioma: no
	h.Set("Cache-Control", "no-store")
	if err := e.CSV(w); err != nil {
		s.logErr(r, err)
	}
}

func (s *Server) savedSearchGoal(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	s.evolutionPost(w, r, func(id uuid.UUID) (string, error) {
		var goal *int
		if v := strings.TrimSpace(r.PostForm.Get("meta")); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil {
				return "", searchwatch.ErrGoal
			}
			goal = &n
		}
		said := textos.CodigoBuscaGoalRemoved.T(r.Context())
		if goal != nil {
			said = textos.CodigoBuscaGoalSaved.T(r.Context())
		}
		return said, s.searchWatches().SetGoal(r.Context(), u.ID, id, goal)
	})
}

func (s *Server) savedSearchSample(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	s.evolutionPost(w, r, func(id uuid.UUID) (string, error) {
		var since uint64
		if v := strings.TrimPrefix(strings.TrimSpace(r.PostForm.Get("desde")), "@"); v != "" {
			n, err := strconv.ParseUint(v, 10, 32)
			if err != nil {
				return "", searchwatch.ErrSampleFrom
			}
			since = n
		}
		n, err := s.searchWatches().Sample(r.Context(), authz.ActorOf(u), u.ID, id, since)
		return textos.CodigoBuscaSampleAsked.T(r.Context(), n), err
	})
}

// evolutionPost hace un cambio de la página de evolución y vuelve a ella con lo que pasó.
func (s *Server) evolutionPost(w http.ResponseWriter, r *http.Request, do func(uuid.UUID) (string, error)) {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	if err := r.ParseForm(); err != nil {
		s.fail(w, r, http.StatusBadRequest, textos.CodigoBuscaBadForm.T(r.Context()), textos.CodigoBuscaReloadRetry.T(r.Context()))
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.evolutionFail(w, r, searchwatch.ErrNotFound)
		return
	}
	said, err := do(id)
	if err != nil {
		s.evolutionFail(w, r, err)
		return
	}
	s.avisoSet(w, "ok", said)
	http.Redirect(w, r, "/ajustes/busquedas/"+id.String(), http.StatusSeeOther)
}
