package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path"
	"strconv"
	"time"

	"jighub/internal/celdas"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/md"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// Cambios por celdas (docs/diseno/CAMBIOS-POR-CELDAS.md): diff.json?celdas=1 compara las dos versiones de un CSV, un TSV o un
// cuaderno de Jupyter de un cambio o de un rango. Lo ve quien ve el archivo; el diff de líneas sigue estando.

// cellsMemory es lo que se aparta mientras se leen las dos versiones y se arma la comparación: dos cuadernos en el tope, con
// sus celdas decodificadas y el JSON de salida, o dos tablas de 1 MiB con todas sus celdas sueltas.
const cellsMemory = 96 << 20

var errNoCells = errors.New("el archivo no está en ninguno de los dos lados") // idioma: no (no se enseña)

// cellsKind dice si de un archivo hay comparación por celdas, por su extensión.
func cellsKind(rel string) string { return celdas.KindOf(rel) }

// maxPaintedHTML es lo que suma el markdown pintado de una comparación; pasado, o pasado el plazo, quedan las líneas.
const maxPaintedHTML = 1 << 20

// paintCells pinta el markdown de las celdas de texto con el mismo pintor y limpiador que el resto del sitio. Los enlaces
// relativos de cada lado se resuelven en su @N. busy dice que alguna no salió porque no había hueco: no se guarda. late, que
// se acabó el tiempo, que también gasta la espera: se guarda solo cutKept.
func paintCells(ctx context.Context, ref vbase.ProjectRef, res *celdas.Result, old, file string, a, b uint64) (busy, late bool) {
	if res.Notebook == nil {
		return false, false
	}
	l := vbase.CodeLinks{Base: ref.Base(), Trunk: ref.Trunk}
	options := func(rel string, tx uint64) md.Options {
		dir := path.Dir(rel)
		if dir == "." {
			dir = ""
		}
		return md.Options{Ctx: ctx, Dir: dir, FileBase: l.FileBase(tx), RawBase: l.RawBase(tx)}
	}
	before, after := options(old, a), options(file, b)
	written, images, start, skipped := 0, vcodigo.MaxAttachmentHTML/2, time.Now(), false
	lang := celdas.Drawing(file) // un mapa o una pieza: cada lado es su dibujo
	paint := func(src string, att map[string]string, mo md.Options) string {
		if src == "" {
			return ""
		}
		if written >= maxPaintedHTML || time.Since(start) >= vcodigo.MaxNotebookHighlight {
			skipped, late = true, late || written < maxPaintedHTML
			return ""
		}
		var out string
		if lang != "" {
			if out = md.Figure(lang, src); out == "" {
				skipped = true
				return ""
			}
		} else {
			var err error
			if out, err = md.RenderWith([]byte(src), mo); err != nil {
				busy, skipped = busy || errors.Is(err, md.ErrBusy), true
				return ""
			}
		}
		written += len(out)
		out, omitted := vcodigo.Attach(out, att, &images)
		skipped = skipped || omitted
		return out
	}
	for i := range res.Notebook.Cells {
		c := &res.Notebook.Cells[i]
		c.MDBefore = paint(c.SrcBefore, c.AttBefore, before)
		c.MDAfter = paint(c.SrcAfter, c.AttAfter, after)
	}
	if skipped {
		note := textos.RevisionCompararCompararTextoCeldas
		if res.Kind == "documento" {
			note = textos.RevisionCompararCompararTextoBloques
		}
		res.Notes = append(res.Notes, note.T(ctx))
	}
	return busy, late
}

// cellsBody es la respuesta ya armada; si algo no se pudo pintar por falta de hueco, no se guarda.
type cellsBody struct {
	body       []byte
	busy, late bool
}

func (c cellsBody) Degraded() bool { return c.busy }

// Lasts es cuánto se puede guardar; 0, sin plazo.
func (c cellsBody) Lasts() time.Duration {
	if c.late {
		return vbase.CutKept
	}
	return 0
}

// compareWeight es lo que aparta la ruta del diff de un rango: comparar por celdas pide lo suyo.
func compareWeight(r *http.Request) int64 {
	if r.URL.Query().Get("celdas") != "" {
		return capped(cellsMemory)
	}
	return compareMemory
}

// cellsSide lee una versión. data nil sin why es que allí no está. @0 es el árbol vacío (para jig, tx 0 sería la punta).
func (s *Server) cellsSide(ctx context.Context, ref vbase.ProjectRef, tx uint64, rel string, limit int64) (data []byte, hash, why string, err error) {
	if tx == 0 {
		return nil, "", "", nil
	}
	p := ref.Project
	info, err := s.catMemo(ctx, p, tx, rel)
	if jigd.IsNotFound(err) {
		return nil, "", "", nil
	}
	if err != nil {
		return nil, "", "", err
	}
	if info.Target != "" || (info.Kind != "" && info.Kind != "file") {
		return nil, "", textos.RevisionCompararCompararNoCorriente.T(ctx), nil
	}
	if info.Size > limit {
		return nil, "", textos.RevisionCompararCompararPesaCeldas.T(ctx, idioma.Tamano(ctx, info.Size), idioma.Tamano(ctx, limit)), nil
	}
	data, _, err = s.jd.ReadFile(ctx, p.JigdProject, tx, rel, limit)
	if err != nil {
		return nil, "", "", err
	}
	if data == nil {
		data = []byte{}
	}
	return data, info.Hash, "", nil
}

// compareCells arma la comparación; nil si el archivo no está en ninguno de los dos lados.
func (s *Server) compareCells(ctx context.Context, ref vbase.ProjectRef, a, b uint64, old, file string) (*celdas.Result, error) {
	kind := cellsKind(file)
	limit := cellsLimit(kind)
	if cellsKind(old) != kind { // renombrado desde otra cosa: la versión de antes no se lee como esto
		res := celdas.OtherKind(file, old)
		res.Why = celdas.WhyIn(ctx, res, old)
		return &res, nil
	}
	before, beforeHash, why, err := s.cellsSide(ctx, ref, a, old, limit)
	if err != nil {
		return nil, err
	}
	if why != "" {
		return &celdas.Result{Kind: kind, Why: why}, nil
	}
	after, afterHash, why, err := s.cellsSide(ctx, ref, b, file, limit)
	if err != nil {
		return nil, err
	}
	if why != "" {
		return &celdas.Result{Kind: kind, Why: why}, nil
	}
	if before == nil && after == nil {
		return nil, nil
	}
	if beforeHash != "" && beforeHash == afterHash {
		return &celdas.Result{Kind: kind, Why: textos.RevisionCompararCompararMismoContenido.T(ctx)}, nil
	}
	res := celdas.Compare(ctx, old, file, before, after)
	res.Why = celdas.WhyIn(ctx, res, old)
	return &res, ctx.Err()
}

// cellsLimit es lo que puede pesar cada versión.
func cellsLimit(kind string) int64 {
	if kind == "cuaderno" {
		return vcodigo.MaxNotebookBytes
	}
	return vbase.MaxViewBytes
}

// propCellsJSON es diff.json?celdas=1 de una propuesta. Como al comparar versiones (desde.go), pide sesión porque lee de jig;
// quien llama ya comprobó que se ve la propuesta.
func (s *Server) propCellsJSON(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User, pr proposals.Proposal) {
	if u == nil {
		s.writeJSON(w, http.StatusUnauthorized, map[string]string{"error": textos.RevisionCompararCompararEntraCeldas.T(r.Context())})
		return
	}
	file, err := cleanPath(r.URL.Query().Get("archivo"))
	kind := cellsKind(file)
	if err != nil || kind == "" {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": textos.RevisionCompararCompararRutaInvalida.T(r.Context())})
		return
	}
	ctx, release, err := s.props.ReserveSides(r.Context(), pr, cellsMemory)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	defer release()
	sides, found, err := s.props.FileSides(ctx, ref.Project, pr, file, int(cellsLimit(kind)))
	switch {
	case err != nil:
		s.writeJSON(w, http.StatusInternalServerError, map[string]string{"error": ownFault(ctx, textos.RevisionCompararCompararNoLeimosArchivo.T(ctx), err)})
	case !found:
		s.writeJSON(w, http.StatusNotFound, map[string]string{"error": textos.RevisionCompararCompararVersionNoToca.T(ctx)})
	case sides.Why != "":
		s.writeBuiltJSON(ctx, w, celdas.Result{Kind: kind, Why: sides.Why})
	default:
		res := celdas.Compare(ctx, sides.OldPath, file, sides.Before, sides.After)
		res.Why = celdas.WhyIn(ctx, res, sides.OldPath)
		paintCells(ctx, ref, &res, sides.OldPath, file, pr.BaseTx, pr.BaseTx)
		s.writeBuiltJSON(ctx, w, res)
	}
}

// propCompareCellsJSON es diff.json?desde=K&celdas=1: el archivo como lo dejaba la versión K contra como lo deja la actual.
// Quien llama ya comprobó la sesión, que se ve la propuesta y que K es anterior.
func (s *Server) propCompareCellsJSON(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, pr proposals.Proposal, from int) {
	file, err := cleanPath(r.URL.Query().Get("archivo"))
	kind := cellsKind(file)
	if err != nil || kind == "" {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": textos.RevisionCompararCompararRutaInvalida.T(r.Context())})
		return
	}
	ctx, release, err := s.props.ReserveCompareSides(r.Context(), pr, from, cellsMemory)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	defer release()
	sides, mixed, found, err := s.props.CompareFileSides(ctx, ref.Project, pr, from, file, int(cellsLimit(kind)))
	switch {
	case proposals.IsUserError(err):
		s.writeJSON(w, http.StatusConflict, map[string]string{"error": proposals.Mensaje(ctx, err)})
	case err != nil:
		s.writeJSON(w, http.StatusInternalServerError, map[string]string{"error": ownFault(ctx, textos.RevisionCompararCompararNoVersiones.T(ctx), err)})
	case !found:
		s.writeJSON(w, http.StatusNotFound, map[string]string{"error": textos.RevisionCompararCompararIgualVersiones.T(ctx)})
	case sides.Why != "":
		s.writeBuiltJSON(ctx, w, celdas.Result{Kind: kind, Why: sides.Why})
	default:
		res := celdas.Compare(ctx, sides.OldPath, file, sides.Before, sides.After)
		res.Why = celdas.WhyIn(ctx, res, sides.OldPath)
		paintCells(ctx, ref, &res, sides.OldPath, file, pr.BaseTx, pr.BaseTx)
		if mixed {
			res.Notes = append(res.Notes, textos.RevisionUnionDesdeMezclado.T(ctx))
		}
		s.writeBuiltJSON(ctx, w, res)
	}
}

// cellsDiffJSON contesta diff.json?celdas=1. Como en imageDiffJSON, a es el @N de antes, b el de después, «antes» la ruta que
// tenía el archivo si se renombró, y quien llama ya comprobó que se ve el proyecto.
func (s *Server) cellsDiffJSON(ctx context.Context, w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, a, b uint64, file string) {
	old, err := cleanPath(r.URL.Query().Get("antes"))
	if err != nil || file == "" || cellsKind(file) == "" {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": textos.RevisionCompararCompararRutaInvalida.T(r.Context())})
		return
	}
	if old == "" {
		old = file
	}
	p := ref.Project
	// Un @N que aún no existe daría «todo quitado», y eso no puede quedarse en la memoria.
	if st, err := s.loadStatus(ctx, p); err != nil || b > st.Tip {
		s.writeJSON(w, http.StatusNotFound, map[string]string{"error": textos.RevisionCompararCompararNoExisteN.T(ctx)})
		return
	}
	ctx, release, err := tope.Heavy.Reserve(ctx, capped(cellsMemory)) // en /diff-rango ya está apartado y no toma más
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	defer release()
	ctx = celdas.ForWeb(ctx) // los avisos van en el idioma de quien mira, y la memoria lo lleva en la clave
	key := "celdas:" + string(idioma.Actual(ctx)) + ":" + s.ambito(ctx, p) + ":" + strconv.FormatUint(a, 10) + ":" + strconv.FormatUint(b, 10) + ":" + old + "\x00" + file
	built, err := memoPainted(ctx, s.cache, key, func() (cellsBody, error) {
		res, err := s.compareCells(ctx, ref, a, b, old, file)
		if err != nil {
			return cellsBody{}, err
		}
		if res == nil {
			return cellsBody{}, errNoCells // sin guardar
		}
		busy, late := paintCells(ctx, ref, res, old, file, a, b)
		body, err := json.Marshal(res)
		return cellsBody{body, busy, late}, err
	})
	if errors.Is(err, errNoCells) {
		s.writeJSON(w, http.StatusNotFound, map[string]string{"error": textos.RevisionCompararCompararNoEnProyecto.T(ctx)})
		return
	}
	if err != nil {
		s.writeJSON(w, http.StatusBadGateway, map[string]string{"error": ownFault(ctx, textos.RevisionCompararCompararNoArchivo.T(ctx), err)})
		return
	}
	body := built.body
	tope.Heavy.Yield(ctx, int64(cap(body))) // quien lea despacio no retiene lo de armarla
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	cacheControl := cacheSoloPublico(p, "private, max-age=86400") // los dos @N ya no cambian
	if built.busy || built.late {
		cacheControl = "no-store"
	}
	w.Header().Set("Cache-Control", cacheControl)
	_, _ = w.Write(body)
}
