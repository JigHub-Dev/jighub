package web

// resumen.json de un @N, de una comparación (dentro de un tronco, entre dos o entre proyectos) y de una propuesta: el mismo
// resumen de revisión de la API (docs/diseno/RESUMEN-DE-REVISION.md), con los permisos de su diff.json.

import (
	"net/http"
	"strconv"

	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/resumenrev/cargar"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
	"jighub/internal/web/vistas/vbase"
)

// reviewSummaryMemory es lo que se lee de antes y después (8 MB) y lo que cuesta analizarlo.
const reviewSummaryMemory = 64 << 20

func (s *Server) changeReviewSummaryJSON(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	tx, ok := parseTx(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	ctx, release, err := tope.Heavy.Reserve(r.Context(), capped(reviewSummaryMemory))
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	defer release()
	out, err := cargar.Change(ctx, s.fijas(ref.Project), ref.Project.JigdProject, tx, jigd.TrunkOf(ctx) == "")
	switch {
	case jigd.IsNotFound(err):
		s.writeJSON(w, http.StatusNotFound, map[string]string{"error": textos.EnjambreAccesoCambioNoEsta.T(ctx)})
	case err != nil:
		s.writeJSON(w, http.StatusBadGateway, map[string]string{"error": jigd.PlainIn(r.Context(), err)})
	default:
		s.writeBuiltJSON(ctx, w, out)
	}
}

// rangeReviewSummaryJSON resume la diferencia neta de una comparación, dentro de un tronco o entre dos.
func (s *Server) rangeReviewSummaryJSON(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if from, to, ok := parseCrossRange(r.PathValue("range")); ok { // comparar_troncos.go
		s.crossReviewSummaryJSON(w, r, ref, from, to)
		return
	}
	trunk, a, b, ok := parseRangeT(r.PathValue("range"))
	if !ok || a == 0 || a >= b {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": textos.EnjambreAccesoRangoInvalido.T(r.Context())})
		return
	}
	scoped, ref, ok := s.scopeTrunk(w, r, ref, trunk)
	if !ok {
		return
	}
	ctx, release, err := tope.Heavy.Reserve(scoped, capped(reviewSummaryMemory))
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	defer release()
	out, err := cargar.Range(ctx, s.fijas(ref.Project), ref.Project.JigdProject, a, b, jigd.TrunkOf(ctx) == "")
	switch {
	case jigd.IsNotFound(err):
		s.writeJSON(w, http.StatusNotFound, map[string]string{"error": textos.EnjambreAccesoRangoNoEsta.T(ctx)})
	case err != nil:
		s.writeJSON(w, http.StatusBadGateway, map[string]string{"error": jigd.PlainIn(r.Context(), err)})
	default:
		s.writeBuiltJSON(ctx, w, out)
	}
}

func (s *Server) crossReviewSummaryJSON(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, a, b crossPoint) {
	why, err := s.crossCheck(r.Context(), ref.Project, a, b)
	if err != nil {
		s.writeJSON(w, http.StatusBadGateway, map[string]string{"error": ownFault(r.Context(), textos.EnjambreAccesoSinDiff.T(r.Context()), err)})
		return
	}
	if why != "" {
		s.writeJSON(w, http.StatusNotFound, map[string]string{"error": why})
		return
	}
	ctx, release, err := tope.Heavy.Reserve(r.Context(), capped(reviewSummaryMemory))
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	defer release()
	out, err := cargar.Cross(ctx, s.fijas(ref.Project), ref.Project.JigdProject, cargar.Point(a), cargar.Point(b))
	switch {
	case jigd.IsNotFound(err):
		s.writeJSON(w, http.StatusNotFound, map[string]string{"error": textos.EnjambreAccesoRangoNoEsta.T(ctx)})
	case err != nil:
		s.writeJSON(w, http.StatusBadGateway, map[string]string{"error": jigd.PlainIn(r.Context(), err)})
	default:
		s.writeBuiltJSON(ctx, w, out)
	}
}

// compareProjectsSummaryJSON resume comparar-con: pide sesión y decide los permisos de los dos lados como su diff.
func (s *Server) compareProjectsSummaryJSON(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if u == nil {
		s.writeJSON(w, http.StatusUnauthorized, map[string]string{"error": textos.EnjambreAccesoEntraComparar.T(r.Context())})
		return
	}
	ctx := r.Context()
	ask, ok := compareParams(r)
	if !ok {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": textos.EnjambreAccesoPeticionInvalida.T(ctx)})
		return
	}
	pair, err := s.comparePair(ctx, ref, u, ask)
	if err != nil {
		s.compareFail(ctx, w, err)
		return
	}
	res, err := s.compareWalk(ctx, pair)
	if err != nil {
		s.compareFail(ctx, w, err)
		return
	}
	out, err := cargar.Projects(ctx, s.jd, pair, res)
	if err != nil {
		s.compareFail(ctx, w, err)
		return
	}
	s.writeBuiltJSON(ctx, w, out)
}

// propReviewSummaryJSON pide sesión, como comparar por celdas: lee la base de jig.
func (s *Server) propReviewSummaryJSON(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	if u == nil {
		s.writeJSON(w, http.StatusUnauthorized, map[string]string{"error": textos.EnjambreAccesoEntraResumenPropuesta.T(r.Context())})
		return
	}
	if r.URL.Query().Get("desde") != "" { // solo lo que cambió desde esa versión, como diff.json?desde= (desde.go)
		s.propReviewSummarySinceJSON(w, r, ref, pr)
		return
	}
	ctx, release, err := s.props.ReserveSides(r.Context(), pr, reviewSummaryMemory)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	defer release()
	out, err := cargar.Proposal(ctx, s.fijas(ref.Project), s.props, ref.Project, pr)
	if err != nil {
		s.writeJSON(w, http.StatusInternalServerError, map[string]string{"error": ownFault(ctx, textos.EnjambreAccesoSinResumenPropuesta.T(ctx), err)})
		return
	}
	s.writeBuiltJSON(ctx, w, out)
}

// propReviewSummarySinceJSON es resumen.json?desde=K: de la versión K a la actual. Quien llama ya comprobó la sesión.
func (s *Server) propReviewSummarySinceJSON(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, pr proposals.Proposal) {
	from, err := strconv.Atoi(r.URL.Query().Get("desde"))
	if err != nil || from < 1 || from >= pr.Rev {
		s.writeJSON(w, http.StatusNotFound, map[string]string{"error": textos.EnjambreAccesoVersionNoAnterior.T(r.Context())})
		return
	}
	ctx, release, err := s.props.ReserveCompareSides(r.Context(), pr, from, reviewSummaryMemory)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	defer release()
	out, why, err := cargar.Since(ctx, s.fijas(ref.Project), s.props, ref.Project, pr, from)
	switch {
	case proposals.IsUserError(err):
		s.writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
	case err != nil:
		s.writeJSON(w, http.StatusInternalServerError, map[string]string{"error": ownFault(ctx, textos.EnjambreAccesoSinResumenCambios.T(ctx), err)})
	case why != "":
		s.writeJSON(w, http.StatusConflict, map[string]string{"error": why})
	default:
		s.writeBuiltJSON(ctx, w, out)
	}
}
