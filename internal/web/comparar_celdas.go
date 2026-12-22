package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path"
	"strconv"
	"strings"

	"jighub/internal/celdas"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// Cambios por celdas (docs/diseno/CAMBIOS-POR-CELDAS.md): diff.json?celdas=1 compara las dos versiones de un CSV, un TSV o un
// cuaderno de Jupyter de un cambio o de un rango. Lo ve quien ve el archivo; el diff de líneas sigue estando.

// cellsMemory es lo que se aparta mientras se leen las dos versiones y se arma la comparación: dos cuadernos en el tope, con
// sus celdas decodificadas y el JSON de salida, o dos tablas de 1 MiB con todas sus celdas sueltas.
const cellsMemory = 96 << 20

var errNoCells = errors.New("el archivo no está en ninguno de los dos lados")

// cellsKind dice si de un archivo hay comparación por celdas, por su extensión.
func cellsKind(rel string) string {
	switch strings.ToLower(path.Ext(rel)) {
	case ".csv", ".tsv":
		return "tabla"
	case ".ipynb":
		return "cuaderno"
	}
	return ""
}

// compareWeight es lo que aparta la ruta del diff de un rango: comparar por celdas pide lo suyo.
func compareWeight(r *http.Request) int64 {
	if r.URL.Query().Get("celdas") != "" {
		return capped(cellsMemory)
	}
	return compareMemory
}

// cellsSide lee una versión. data nil sin why es que allí no está. @0 es el árbol vacío (para jig, tx 0 sería la punta).
func (s *Server) cellsSide(ctx context.Context, ref ProjectRef, tx uint64, rel string, limit int64) (data []byte, hash, why string, err error) {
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
		return nil, "", "No es un archivo corriente.", nil
	}
	if info.Size > limit {
		return nil, "", "Pesa " + humanSize(info.Size) + ": para compararlo por celdas el tope es " + humanSize(limit) + " por versión.", nil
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
func (s *Server) compareCells(ctx context.Context, ref ProjectRef, a, b uint64, old, file string) (*celdas.Result, error) {
	kind := cellsKind(file)
	limit := cellsLimit(kind)
	if cellsKind(old) != kind { // renombrado desde otra cosa: la versión de antes no se lee como esto
		return otherKind(kind, old), nil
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
		return &celdas.Result{Kind: kind, Why: "Las dos versiones tienen exactamente el mismo contenido."}, nil
	}
	return cellsOf(ctx, old, file, before, after), ctx.Err()
}

// cellsLimit es lo que puede pesar cada versión.
func cellsLimit(kind string) int64 {
	if kind == "cuaderno" {
		return maxNotebookBytes
	}
	return maxViewBytes
}

func otherKind(kind, old string) *celdas.Result {
	return &celdas.Result{Kind: kind, Why: "Antes era otro tipo de archivo (" + path.Base(old) + ")."}
}

// cellsOf compara dos versiones ya leídas; nil es «no existe».
func cellsOf(ctx context.Context, old, file string, before, after []byte) *celdas.Result {
	var res celdas.Result
	if cellsKind(file) == "cuaderno" {
		res = celdas.Notebooks(ctx, before, after)
	} else {
		sep := func(rel string) rune {
			if strings.EqualFold(path.Ext(rel), ".tsv") {
				return '\t'
			}
			return 0 // se detecta
		}
		res = celdas.Tables(ctx, before, after, sep(old), sep(file))
	}
	return &res
}

// propCellsJSON es diff.json?celdas=1 de una propuesta. Como al comparar versiones (desde.go), pide sesión porque lee de jig;
// quien llama ya comprobó que se ve la propuesta.
func (s *Server) propCellsJSON(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User, pr proposals.Proposal) {
	if u == nil {
		s.writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "Entra para comparar por celdas."})
		return
	}
	file, err := cleanPath(r.URL.Query().Get("archivo"))
	kind := cellsKind(file)
	if err != nil || kind == "" {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ruta inválida"})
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
		s.writeJSON(w, http.StatusInternalServerError, map[string]string{"error": ownFault(ctx, "No pudimos leer el archivo de la propuesta.", err)})
	case !found:
		s.writeJSON(w, http.StatusNotFound, map[string]string{"error": "La versión no toca ese archivo."})
	case sides.Why != "":
		s.writeBuiltJSON(ctx, w, celdas.Result{Kind: kind, Why: sides.Why})
	case cellsKind(sides.OldPath) != kind:
		s.writeBuiltJSON(ctx, w, otherKind(kind, sides.OldPath))
	default:
		s.writeBuiltJSON(ctx, w, cellsOf(ctx, sides.OldPath, file, sides.Before, sides.After))
	}
}

// cellsDiffJSON contesta diff.json?celdas=1. Como en imageDiffJSON, a es el @N de antes, b el de después, «antes» la ruta que
// tenía el archivo si se renombró, y quien llama ya comprobó que se ve el proyecto.
func (s *Server) cellsDiffJSON(ctx context.Context, w http.ResponseWriter, r *http.Request, ref ProjectRef, a, b uint64, file string) {
	old, err := cleanPath(r.URL.Query().Get("antes"))
	if err != nil || file == "" || cellsKind(file) == "" {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ruta inválida"})
		return
	}
	if old == "" {
		old = file
	}
	p := ref.Project
	// Un @N que aún no existe daría «todo quitado», y eso no puede quedarse en la memoria.
	if st, err := s.loadStatus(ctx, p); err != nil || b > st.Tip {
		s.writeJSON(w, http.StatusNotFound, map[string]string{"error": "Ese @N todavía no existe."})
		return
	}
	ctx, release, err := tope.Heavy.Reserve(ctx, capped(cellsMemory)) // en /diff-rango ya está apartado y no toma más
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	defer release()
	key := "celdas:" + scopeKey(ctx, p) + ":" + strconv.FormatUint(a, 10) + ":" + strconv.FormatUint(b, 10) + ":" + old + "\x00" + file
	body, err := memo(s.cache, key, forever, func() ([]byte, error) {
		res, err := s.compareCells(ctx, ref, a, b, old, file)
		if err != nil {
			return nil, err
		}
		if res == nil {
			return nil, errNoCells // sin guardar
		}
		return json.Marshal(res)
	})
	if errors.Is(err, errNoCells) {
		s.writeJSON(w, http.StatusNotFound, map[string]string{"error": "Ese archivo o ese cambio no están en el proyecto."})
		return
	}
	if err != nil {
		s.writeJSON(w, http.StatusBadGateway, map[string]string{"error": ownFault(ctx, "jig no pudo dar el archivo.", err)})
		return
	}
	tope.Heavy.Yield(ctx, int64(cap(body))) // quien lea despacio no retiene lo de armarla
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", cacheSoloPublico(p, "private, max-age=86400")) // los dos @N ya no cambian
	_, _ = w.Write(body)
}
