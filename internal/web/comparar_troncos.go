package web

// Comparar entre dos troncos: /comparar/v1@3..v2@5 (principal, como `@70` delante o `principal@80` detrás). Es lo que enseña
// «Ver el diff completo» de dos versiones cortadas en troncos distintos. jig da el diff neto entre los dos árboles; la lista de
// cambios intermedios es la de cada línea desde su punto común (trunks.Diverge). No hay motivo por línea ni comparación por celdas.
// Acabada en .patch o .diff se descarga como parche.

import (
	"context"
	"log/slog"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
	"jighub/internal/trunks"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// crossChanges es cuántos cambios de cada línea lista la página.
const crossChanges = 100

// crossPoint es un @N de un tronco ("" es principal).
type crossPoint struct {
	Trunk string
	Tx    uint64
}

// jigRef es el punto como lo entiende jig dentro de un rango entre troncos, con el nombre del tronco.
func (x crossPoint) jigRef() string {
	name := x.Trunk
	if name == "" {
		name = jigd.Principal
	}
	return name + "@" + strconv.FormatUint(x.Tx, 10)
}

var crossRangeRe = regexp.MustCompile(`^(?:([a-z0-9][a-z0-9._~-]*)@|@)?(\d+)\.\.([a-z0-9][a-z0-9._~-]*)@(\d+)$`)

// parseCrossRange lee un rango con el tronco también en el segundo punto. Los demás rangos son de parseRangeT.
func parseCrossRange(s string) (a, b crossPoint, ok bool) {
	m := crossRangeRe.FindStringSubmatch(s)
	if m == nil {
		return a, b, false
	}
	point := func(slug, n string) (crossPoint, bool) {
		name := trunkFromSlug(slug)
		if name == jigd.Principal {
			name = ""
		}
		tx, err := strconv.ParseUint(n, 10, 64)
		return crossPoint{name, tx}, err == nil && tx > 0 && (name == "" || trunkNameRE.MatchString(name))
	}
	a, okA := point(m[1], m[2])
	b, okB := point(m[3], m[4])
	return a, b, okA && okB
}

// crossSeg es el segmento de dirección de un rango entre troncos.
func crossSeg(a, b crossPoint) string {
	if b.Trunk == "" {
		return vbase.RefSeg(a.Trunk, a.Tx) + ".." + jigd.Principal + "@" + strconv.FormatUint(b.Tx, 10)
	}
	return vbase.RefSeg(a.Trunk, a.Tx) + ".." + vbase.RefSeg(b.Trunk, b.Tx)
}

// crossHistory lee los cambios intermedios. Si no se puede, la página sale sin ellos: el diff no depende de la lista.
func (s *Server) crossHistory(ctx context.Context, p store.Project, a, b crossPoint) (*trunks.Divergence, map[string]vbase.DeLaPropuesta) {
	point := func(x crossPoint) trunks.Point {
		if x.Trunk == "" {
			return trunks.Point{Trunk: trunks.Principal, Tx: x.Tx}
		}
		return trunks.Point{Trunk: x.Trunk, Tx: x.Tx}
	}
	kept, err := memo(s.cache, "cmpcrosslog:"+s.ambito(ctx, p)+":"+a.jigRef()+".."+b.jigRef(), time.Hour, func() (*trunks.Divergence, error) {
		list, err := s.jd.Trunks(jigd.WithTrunk(ctx, ""), p.JigdProject)
		if err != nil {
			return nil, err
		}
		return trunks.Diverge(ctx, s.jd, p.JigdProject, trunks.FromInfos(list.Trunks), point(a), point(b), crossChanges)
	})
	if err != nil || kept == nil {
		if err != nil {
			slog.WarnContext(ctx, "no se pudieron leer los cambios entre troncos", "proyecto", p.Slug, "error", err)
		}
		return nil, nil
	}
	// Lo guardado no se toca: los títulos se ponen sobre una copia.
	out := *kept
	out.OnlyTo, out.OnlyFrom = slices.Clone(kept.OnlyTo), slices.Clone(kept.OnlyFrom)
	motive := func(c *trunks.LineChange) *string { return &c.Motive }
	key := func(c *trunks.LineChange) string { return c.Trunk + vbase.Txs(c.Tx) }
	from := titleListed(ctx, s, p.ID, out.OnlyTo, key, motive)
	maps.Copy(from, titleListed(ctx, s, p.ID, out.OnlyFrom, key, motive))
	return &out, from
}

// comparePatchCross es el parche de un rango entre troncos.
func (s *Server) comparePatchCross(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, a, b crossPoint, ext string) {
	why, err := s.crossCheck(r.Context(), ref.Project, a, b)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if why != "" {
		s.fail(w, r, http.StatusNotFound, textos.RevisionCompararCompararNoExistePunto.T(r.Context()), why)
		return
	}
	ctx, release, err := tope.Heavy.Reserve(r.Context(), compareMemory)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	defer release()
	mail := ""
	if ext == "patch" {
		mail = proposals.PatchMail(proposals.Proposal{Title: textos.RevisionCompararCompararCambiosDeA.T(ctx, a.jigRef(), b.jigRef())})
	}
	file := func(x crossPoint) string {
		return strings.ReplaceAll(strings.ReplaceAll(x.jigRef(), "@", "-"), "/", "-")
	}
	s.writePatch(jigd.WithTrunk(ctx, ""), w, r, ref.Project, a.jigRef()+".."+b.jigRef(), "", mail, ref.Project.Slug+"-"+file(a)+"-"+file(b)+"."+ext)
}

// crossCheck comprueba que los dos puntos existen; si no, dice por qué.
func (s *Server) crossCheck(ctx context.Context, p store.Project, points ...crossPoint) (string, error) {
	for _, x := range points {
		var tip uint64
		if x.Trunk == "" {
			st, err := s.loadStatus(jigd.WithTrunk(ctx, ""), p)
			if err != nil {
				return "", err
			}
			tip = st.Tip
		} else {
			t, found, err := s.trunkInfo(ctx, p, x.Trunk)
			if err != nil {
				return "", err
			}
			if !found {
				return textos.RevisionCompararCompararSinTroncoLlamado.T(ctx, x.Trunk), nil
			}
			tip = t.Tip
		}
		if x.Tx > tip {
			return textos.RevisionCompararCompararPuntoNoExiste.T(ctx, x.jigRef(), strconv.FormatUint(tip, 10)), nil
		}
	}
	return "", nil
}

func (s *Server) codeCompareCross(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User, a, b crossPoint) {
	ctx := r.Context()
	p := ref.Project
	why, err := s.crossCheck(ctx, p, a, b)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if why != "" {
		s.fail(w, r, http.StatusNotFound, textos.RevisionCompararCompararNoExistePunto.T(r.Context()), why)
		return
	}
	from, to := vbase.RefSeg(a.Trunk, a.Tx), vbase.RefSeg(b.Trunk, b.Tx)
	pg, err := s.projectPage(ctx, ref, u, "tronco", textos.RevisionCompararCompararRango.T(ctx, from+".."+to),
		vbase.Crumb{Label: textos.RevisionCompararCompararTroncos.T(ctx), Href: ref.Base() + "/troncos"}, vbase.Crumb{Label: from + ".." + to})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	spec := a.jigRef() + ".." + b.jigRef()
	d, err := memo(s.cache, "cmpcross:"+s.ambito(ctx, p)+":"+spec, forever, func() (jigd.Diff, error) {
		return s.jd.StatHead(jigd.WithTrunk(ctx, ""), p.JigdProject, spec, "", 1)
	})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	_, at := inTrunk(ctx, ref, b.Trunk)
	_, before := inTrunk(ctx, ref, a.Trunk)
	pg.MotiveRefs = s.conv.Autolinks(ctx, p.ID)
	history, procede := s.crossHistory(ctx, p, a, b)
	s.render(w, r, http.StatusOK, vcodigo.CrossComparePage(vcodigo.CrossCompareVM{
		Page: pg, Base: ref.Base(), From: from, To: to,
		FromHref: vbase.CodeLinks{Base: ref.Base(), Trunk: a.Trunk, Tx: a.Tx}.Tree(""),
		ToHref:   vbase.CodeLinks{Base: ref.Base(), Trunk: b.Trunk, Tx: b.Tx}.Tree(""),
		NFiles:   d.Matching, Added: d.Added, Removed: d.Removed,
		Src:   ref.Base() + "/diff-rango/" + crossSeg(a, b),
		Whole: vbase.WholeAt(&at, b.Tx), View: vbase.ViewAt(&at, b.Tx), ViewBefore: vbase.ViewAt(&before, a.Tx),
		Patch: ref.Base() + "/comparar/" + crossSeg(a, b) + ".patch", Diff: ref.Base() + "/comparar/" + crossSeg(a, b) + ".diff",
		History: history, De: procede,
	}))
}

// codeCompareCrossJSON es el diff de la isla entre dos troncos.
func (s *Server) codeCompareCrossJSON(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, a, b crossPoint) {
	ctx := r.Context()
	p := ref.Project
	if s.colourOff(w, r) {
		return
	}
	rel, errRel := cleanPath(r.URL.Query().Get("ruta"))
	file, errFile := cleanPath(r.URL.Query().Get("archivo"))
	if errRel != nil || errFile != nil {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": textos.RevisionCompararCompararRutaInvalida.T(ctx)})
		return
	}
	why, err := s.crossCheck(ctx, p, a, b)
	if err != nil {
		s.writeJSON(w, http.StatusBadGateway, map[string]string{"error": ownFault(ctx, textos.RevisionCompararCompararNoDiff.T(ctx), err)})
		return
	}
	if why != "" {
		s.writeJSON(w, http.StatusNotFound, map[string]string{"error": why})
		return
	}
	if r.URL.Query().Get("imagen") != "" || r.URL.Query().Get("celdas") != "" {
		s.writeJSON(w, http.StatusNotFound, map[string]string{"error": textos.RevisionCompararCompararSoloMismoTronco.T(ctx)})
		return
	}
	spec := a.jigRef() + ".." + b.jigRef()
	d, err := memo(s.cache, "cmpcrossdiff:"+s.ambito(ctx, p)+":"+spec+":"+rel+":"+file, forever, func() (jigd.Diff, error) {
		if file != "" {
			return s.jd.DiffPath(jigd.WithTrunk(ctx, ""), p.JigdProject, spec, file)
		}
		return s.jd.DiffLight(jigd.WithTrunk(ctx, ""), p.JigdProject, spec, rel)
	})
	if err != nil {
		if jigd.IsNotFound(err) {
			s.writeJSON(w, http.StatusNotFound, map[string]string{"error": textos.RevisionCompararCompararNoEnProyecto.T(ctx)})
			return
		}
		s.writeJSON(w, http.StatusBadGateway, map[string]string{"error": ownFault(ctx, textos.RevisionCompararCompararNoDiff.T(ctx), err)})
		return
	}
	cache := cacheSoloPublico(p, "private, max-age=86400") // ningún @N cambia, en ningún tronco
	if wantsColour(r) && file != "" {
		f := fileOf(d, file)
		s.writeColour(w, ctx, cache, file, f.OldPath, f.Diff)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", cache)
	_ = diffJSON(w, d)
}
