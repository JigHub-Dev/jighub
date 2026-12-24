package api

// `GET …/changed?since=@N`: qué entró después de @N en las rutas y símbolos que alguien vigila, en una respuesta corta, con
// quién, por qué y si tocó sus líneas. Con `wait` aguarda a que haya algo, sin ocupar puesto del freno de lo caro: comparte
// los sitios de las esperas (eventos_espera.go). `land-status?since=` contesta lo mismo de las rutas que se van a cambiar.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/debajo"
	"jighub/internal/jigd"
	"jighub/internal/sobrecarga"
	"jighub/internal/store"
	"jighub/internal/symbols"
)

const (
	maxWatchPaths   = 50
	maxWatchSymbols = 20
	maxSymbolFiles  = 10
	// maxSameName son las definiciones de un mismo nombre en un archivo que se siguen una a una.
	maxSameName       = 200
	maxSymbolFileSize = 1 << 20
	underLimit        = 50
	maxUnderLimit     = 200
)

// underJSON es la respuesta; la arma internal/debajo, que también usa la web.
type underJSON = debajo.Under

// underWatch es lo vigilado de una pregunta.
type underWatch struct{ debajo.Watch }

// underWatchOf arma lo vigilado; con falso ya respondió.
func (a *API) underWatchOf(w http.ResponseWriter, ctx context.Context, p store.Project, since string, paths, names []string) (*underWatch, bool) {
	bad := func(field, msg, want string) (*underWatch, bool) {
		failDetails(w, http.StatusBadRequest, "invalid_request", msg, campoerr.Dato{Field: field, Expected: want})
		return nil, false
	}
	n, err := strconv.ParseUint(strings.TrimPrefix(since, "@"), 10, 63)
	if err != nil {
		return bad("since", "since es el @N desde el que preguntas, como @42.", "un @N")
	}
	if len(paths) > maxWatchPaths {
		return bad("path", "Se miran como mucho 50 rutas en una pregunta.", "hasta 50")
	}
	if len(names) > maxWatchSymbols {
		return bad("symbol", "Se miran como mucho 20 símbolos en una pregunta.", "hasta 20")
	}
	u := &underWatch{*debajo.NewWatch(n)}
	u.Limit = underLimit
	for _, spec := range paths {
		if !u.AddSpec(spec, cleanPath) {
			return bad("path", "path es un archivo, una carpeta acabada en «/» o un archivo con líneas, como src/a.go:10-40.", "una ruta")
		}
	}
	for _, s := range names {
		if !a.watchSymbol(w, ctx, p, u, s) {
			return nil, false
		}
	}
	if len(paths) == 0 && len(names) == 0 {
		u.Prefixes = []string{""}
	}
	return u, true
}

// watchSymbol apunta las líneas que ocupaba en @since un símbolo, «Nombre», «archivo#Nombre» o «archivo#Tipo.Método». El que
// no se encuentra queda en unresolved (y, si decía archivo, se vigila el archivo entero). Con falso ya respondió.
func (a *API) watchSymbol(w http.ResponseWriter, ctx context.Context, p store.Project, u *underWatch, spec string) bool {
	file, name, has := strings.Cut(spec, "#")
	if !has {
		file, name = "", spec
	}
	scope := ""
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		scope, name = name[:i], name[i+1:]
	}
	if !symbols.ValidName(name) || len(scope) > 200 {
		fail(w, http.StatusBadRequest, "invalid_request", "symbol es un nombre, archivo#Nombre o archivo#Tipo.Método.")
		return false
	}
	var files []string
	if file == "" && jigd.TrunkOf(ctx) != "" { // el índice de símbolos es el de principal
		u.Unresolved = append(u.Unresolved, spec)
		return true
	}
	if file != "" {
		rel, valid := cleanPath(file)
		if !valid || rel == "" {
			fail(w, http.StatusBadRequest, "invalid_request", msgBadPath)
			return false
		}
		files = []string{rel}
	} else {
		svc := a.symbolService()
		tip, ok := a.pathIndexReady(w, ctx, p)
		if !ok {
			return false
		}
		for _, at := range []uint64{u.Since, tip} {
			defs, err := svc.Defs(ctx, p, at, name, maxSymbolFiles*3)
			if err != nil {
				fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el índice de símbolos.")
				return false
			}
			for _, d := range defs {
				if len(files) < maxSymbolFiles && !slices.Contains(files, d.Path) {
					files = append(files, d.Path)
				}
			}
		}
	}
	found := false
	for _, f := range files {
		var data []byte
		if u.Since > 0 {
			b, _, err := a.t.JD.ReadFile(ctx, p.JigdProject, u.Since, f, maxSymbolFileSize)
			if err != nil {
				slog.DebugContext(ctx, "api: un símbolo en un archivo que no estaba en la base", "proyecto", p.Slug, "error", err)
			}
			data = b
		}
		lang := symbols.LangOf(f)
		here := false
		if len(data) > 0 && lang != "" {
			extent, matches := symbols.Extender(lang, data), 0
			for _, s := range symbols.Extract(lang, data) {
				if s.Name != name || scope != "" && strings.TrimLeft(s.Scope, "*") != scope {
					continue
				}
				here, found = true, true
				// Un archivo con miles de definiciones del mismo nombre: pasado el tope se vigila de ahí al final, que no deja
				// nada sin mirar.
				if matches++; matches > maxSameName {
					u.AddRange(f, debajo.Range{From: s.Line, To: max(bytes.Count(data, []byte("\n"))+1, s.Line)}, spec)
					break
				}
				u.AddRange(f, debajo.Range{From: s.Line, To: max(extent(s.Line), s.Line)}, spec)
			}
		}
		if here || file != "" {
			u.Files = append(u.Files, f)
		}
	}
	if !found {
		u.Unresolved = append(u.Unresolved, spec)
	}
	return true
}

// underneath mira qué entró en lo vigilado; con falso ya respondió. Los diffs que siguen líneas van con puesto del freno de lo
// caro mientras duran.
func (a *API) underneath(w http.ResponseWriter, ctx context.Context, p store.Project, u *underWatch) (underJSON, bool) {
	out := underJSON{Since: u.Since, Changes: []debajo.UnderChange{}}
	trunk := jigd.TrunkOf(ctx)
	var tip uint64
	if trunk == "" {
		var ok bool
		if tip, ok = a.pathIndexReady(w, ctx, p); !ok {
			return out, false
		}
	} else { // el índice de rutas es el de principal: lo de otro tronco se le pide a jig
		res, err := a.t.JD.Log(ctx, p.JigdProject, 0, 0, 1)
		if err != nil {
			a.failJD(w, err)
			return out, false
		}
		tip = res.Tip
	}
	out.Tip = tip
	if u.Since > tip {
		failDetails(w, http.StatusUnprocessableEntity, "invalid", "since pasa de la punta, que es @"+strconv.FormatUint(tip, 10)+".",
			campoerr.Dato{Field: "since", Expected: "un @N hasta la punta"})
		return out, false
	}
	look := debajo.Looker{Index: a.d.Q, Project: p.ID, Slug: p.Slug, Brake: sobrecarga.Code.Enter,
		Diff: func(ctx context.Context, tx uint64, path string) (jigd.Diff, error) {
			return a.t.JD.DiffTx(ctx, p.JigdProject, tx, path)
		}}
	upto := tip
	if trunk != "" {
		look.Index, upto = &debajo.JigIndex{JD: a.t.JD, Project: p.JigdProject}, debajo.Upto(u.Since, tip)
	}
	out, err := look.Look(ctx, upto, &u.Watch)
	if err == nil {
		out = debajo.Clipped(out, tip)
	}
	var busy *debajo.BrakeError
	switch {
	case errors.As(err, &busy):
		failBrake(w, busy.Err)
		return out, false
	case err != nil:
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el tronco.")
		return out, false
	}
	debajo.Firmar(ctx, a.d.Q, p.ID, out.Changes)
	return out, true
}

// underTag es la etiqueta de la respuesta sin la punta: mientras no cambie lo de uno, quien sondea con If-None-Match recibe
// 304 aunque el tronco avance.
func underTag(x underJSON) string {
	x.Tip, x.Next = 0, 0
	b, err := json.Marshal(x)
	if err != nil {
		return ""
	}
	return etagOf(b)
}

func (a *API) changedSince(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	q := r.URL.Query()
	if a.t.JD == nil || p.JigdUnlinkedName != nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Este proyecto no tiene ahora tronco que mirar.")
		return
	}
	limit := underLimit
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			fail(w, http.StatusBadRequest, "invalid_request", "limit es un número de 1 a 200.")
			return
		}
		limit = min(n, maxUnderLimit)
	}
	wait, good := waitOf(w, r)
	if !good {
		return
	}
	ctx := readTrunk(r).Context()
	u, good := a.underWatchOf(w, ctx, p, q.Get("since"), q["path"], q["symbol"])
	if !good {
		return
	}
	u.Except, u.Limit = q["except_agent"], limit
	waiting, leave := a.startWait(c, wait)
	defer leave()
	var out underJSON
	// Se despierta con que el tronco avance; entre miradas no queda puesto del freno ni conexión tomada.
	pending := func() (bool, error) {
		res, err := a.t.JD.Log(ctx, p.JigdProject, 0, 0, 1)
		return res.Tip > out.Tip, err
	}
	for {
		if out, good = a.underneath(w, ctx, p, u); !good {
			return
		}
		if len(out.Changes) > 0 || out.Incomplete || u.Nothing() || !waiting.nap(ctx, pending) {
			break
		}
		if c, good = a.awake(w, r, c, true); !good {
			return
		}
		// Quien aguardaba puede haber perdido el permiso: se decide antes de cada respuesta.
		if _, p, _, good = a.projectFor(w, r, c); !good {
			return
		}
	}
	if tag := underTag(out); tag != "" {
		w.Header().Set("ETag", tag)
	}
	ok(w, out)
}

func init() {
	docs["GET "+projectGroup+"/changed"] = opDoc{Tag: tTronco, Summary: "Qué cambió desde un @N en mis rutas y símbolos", Public: true, Perm: authz.ProjectRead, Resp: underJSON{},
		Query: []Param{{Name: "since", In: "query", Type: "string", Desc: "El @N desde el que se pregunta, como @42 o 42.", Required: true},
			{Name: "path", In: "query", Type: "string", Desc: "Archivo, carpeta (acabada en «/») o archivo con líneas de @since, como src/a.go:10-40,55. Se repite, hasta 50; sin path ni symbol, todo."},
			{Name: "symbol", In: "query", Type: "string", Desc: "Nombre, archivo#Nombre o archivo#Tipo.Método: se siguen las líneas que ocupaba en @since. Se repite, hasta 20."},
			{Name: "except_agent", In: "query", Type: "string", Desc: "Agente de jig cuyos cambios no cuentan (el propio). Se repite."},
			{Name: "wait", In: "query", Type: "integer", Desc: "Segundos, hasta 30, que aguardar a que entre algo de lo vigilado. Solo con token; hay un tope de esperas a la vez por cuenta."},
			{Name: "limit", In: "query", Type: "integer", Desc: "Cambios que van en la respuesta: 50, hasta 200."},
			{Name: "trunk", In: "query", Type: "string", Desc: "Tronco que se mira; sin él, principal. En otro, cada pregunta mira 100 cambios como mucho (sigue con `next`) y los símbolos van como archivo#Nombre."}}}
}
