package api

// Buscar y reemplazar en un proyecto (docs/diseno/CAMBIOS-EN-LOTE.md). `GET …/replace` enseña qué cambiaría sobre un @N y
// `POST …/replace` lo vuelve a calcular en ese @N y lo entrega a commit (commits.go): un solo cambio o una sola propuesta, con los
// permisos, zonas, claves, aprobaciones y choques de cualquier envío.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/codesearch"
	"jighub/internal/escritura"
	"jighub/internal/idioma"
	"jighub/internal/reemplazo"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
)

func (a *API) registerReplace() {
	a.handle("GET "+projectGroup+"/replace", a.need(a.replacePreview))
	a.handle("POST "+projectGroup+"/replace", a.need(a.replaceApply))
	a.registerReplaceBatch() // reemplazar_lote.go
}

type replaceIn struct {
	BaseTx uint64 `json:"base_tx"`
	Find   string `json:"find"`
	With   string `json:"with"`
	// Mode: "" (texto tal cual), "wildcard" o "regex".
	Mode       string   `json:"mode,omitempty"`
	IgnoreCase bool     `json:"ignore_case,omitempty"`
	Word       bool     `json:"word,omitempty"`
	Paths      []string `json:"paths,omitempty"`
	Exclude    []string `json:"exclude,omitempty"`
	// Files limita a esas rutas exactas: las elegidas en la vista previa.
	Files        []string `json:"files,omitempty"`
	Motive       string   `json:"motive,omitempty"`
	Notes        string   `json:"notes,omitempty"`
	AllowSecrets []string `json:"allow_secrets,omitempty"`
	// Propose deja el cambio como propuesta aunque quien llama pueda entrar directo.
	Propose bool `json:"propose,omitempty"`
}

func (in replaceIn) options() reemplazo.Options {
	return reemplazo.Options{Find: in.Find, With: in.With, Mode: in.Mode, IgnoreCase: in.IgnoreCase, Word: in.Word, Paths: in.Paths, Exclude: in.Exclude, Files: in.Files}
}

type replaceFileJSON struct {
	Path        string `json:"path"`
	Matches     int    `json:"matches"`
	Added       int    `json:"added"`
	Removed     int    `json:"removed"`
	Diff        string `json:"diff,omitempty"`
	DiffOmitted bool   `json:"diff_omitted,omitempty"`
	// Secret: cómo quedaría parece guardar un secreto; aplicar pide su ruta en allow_secrets.
	Secret string `json:"secret,omitempty"`
}

type replaceSkipJSON struct {
	Path string `json:"path"`
	Why  string `json:"why"`
}

type replaceOut struct {
	BaseTx      uint64            `json:"base_tx"`
	Files       []replaceFileJSON `json:"files"`
	Matches     int               `json:"matches"`
	Binary      int               `json:"binary_files,omitempty"`
	Skipped     []replaceSkipJSON `json:"skipped,omitempty"`
	MoreSkipped int               `json:"more_skipped,omitempty"`
	// Incomplete dice por qué `files` no es todo lo que cambiaría; así no se puede aplicar.
	Incomplete string `json:"incomplete,omitempty"`
	// AsProposal: aplicarlo crearía una propuesta en vez de entrar al tronco.
	AsProposal bool `json:"as_proposal"`
}

func replaceView(p reemplazo.Plan, direct bool) replaceOut {
	out := replaceOut{BaseTx: p.Tx, Files: []replaceFileJSON{}, Matches: p.Matches, Binary: p.Binary, MoreSkipped: p.MoreSkipped,
		Incomplete: p.Incomplete, AsProposal: !direct}
	for _, f := range p.Files {
		out.Files = append(out.Files, replaceFileJSON{Path: f.Path, Matches: f.Matches, Added: f.Added, Removed: f.Removed, Diff: f.Diff, DiffOmitted: f.DiffOmitted, Secret: f.Secret})
	}
	for _, s := range p.Skipped {
		out.Skipped = append(out.Skipped, replaceSkipJSON(s))
	}
	return out
}

// proposeOnly marca en el contexto que este envío va como propuesta aunque se pudiera entrar (writesDirect).
type proposeOnly struct{}

// batchRoom lleva en el contexto cuántos archivos le quedan al lote (reemplazar_lote.go).
type batchRoom struct{}

// replaceFor comprueba quién puede y devuelve el proyecto. propose pide propuesta aunque se pueda entrar.
func (a *API) replaceFor(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, store.Project, bool) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return org, p, false
	}
	// Antes de leer nada; commit vuelve a mirarlo todo.
	if !a.writesDirect(r.Context(), c, p) && !a.can(r.Context(), c, authz.ProjectPropose, p) {
		a.deny(w, r, c, authz.ProjectPropose, "project", p.ID.String())
		return org, p, false
	}
	if a.t.JD == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta instalación no puede buscar y reemplazar ahora mismo.")
		return org, p, false
	}
	return org, p, true
}

// replacePlan calcula qué cambiaría, con el freno de las búsquedas. Con falso ya contestó.
func (a *API) replacePlan(w http.ResponseWriter, r *http.Request, p store.Project, tx uint64, o reemplazo.Options, direct bool) (reemplazo.Plan, bool) {
	limits, err := a.t.JD.LandLimits(r.Context())
	if err != nil {
		a.failJD(w, err)
		return reemplazo.Plan{}, false
	}
	if tx != 0 {
		lr, err := a.t.JD.Log(r.Context(), p.JigdProject, 0, 0, 1)
		if err != nil {
			a.failJD(w, err)
			return reemplazo.Plan{}, false
		}
		if tx > lr.Tip {
			fail(w, http.StatusNotFound, "not_found", "Ese cambio todavía no existe: el tronco va en @"+strconv.FormatUint(lr.Tip, 10)+".")
			return reemplazo.Plan{}, false
		}
	}
	plan, err := reemplazo.Run(r.Context(), reemplazo.Env{JD: a.t.JD, DB: a.t.SearchDB}, p, tx, o, escritura.LimitsFor(limits, direct))
	if err != nil {
		a.failReplace(w, r, err)
		return plan, false
	}
	return plan, true
}

func (a *API) failReplace(w http.ResponseWriter, r *http.Request, err error) {
	var bad *reemplazo.Invalid
	var syntax *codesearch.SyntaxError
	var mem *tope.MemoryError
	switch {
	case errors.As(err, &bad) && bad.Field == "mode":
		failDetails(w, http.StatusUnprocessableEntity, "invalid", bad.Msg,
			campoerr.Dato{Field: "mode", Allowed: []string{reemplazo.ModeWildcard, reemplazo.ModeRegex}})
	case errors.As(err, &bad):
		fail(w, http.StatusUnprocessableEntity, "invalid", bad.Msg)
	case errors.As(err, &mem):
		failMemory(w, err)
	case errors.Is(err, codesearch.ErrListTooBig):
		fail(w, http.StatusUnprocessableEntity, "unsupported", "Este proyecto tiene demasiados archivos para leer su lista desde aquí.")
	case errors.Is(err, codesearch.ErrListBusy):
		w.Header().Set("Retry-After", "5")
		fail(w, http.StatusServiceUnavailable, "server_busy", "El servidor está ocupado con otros proyectos grandes. Vuelve a intentarlo en unos segundos.")
	case errors.As(err, &syntax), errors.Is(err, codesearch.ErrBusy), errors.Is(err, codesearch.ErrQuota):
		a.failCodeSearch(w, r, err)
	default:
		a.failJD(w, err)
	}
}

func (a *API) replacePreview(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, good := a.replaceFor(w, r, c)
	if !good {
		return
	}
	q := r.URL.Query()
	flag := func(name string) bool { v, _ := strconv.ParseBool(q.Get(name)); return v }
	var tx uint64
	if v := strings.TrimPrefix(q.Get("base_tx"), "@"); v != "" {
		n, err := strconv.ParseUint(v, 10, 63)
		if err != nil || n == 0 {
			fail(w, http.StatusUnprocessableEntity, "invalid", "base_tx es un @N.")
			return
		}
		tx = n
	}
	if !q.Has("with") {
		fail(w, http.StatusUnprocessableEntity, "invalid", "Falta with, el texto nuevo (vacío para quitar lo que se busca).")
		return
	}
	o := reemplazo.Options{Find: q.Get("find"), With: q.Get("with"), Mode: q.Get("mode"), IgnoreCase: flag("ignore_case"), Word: flag("word"),
		Paths: q["path"], Exclude: q["exclude"], Files: q["file"]}
	direct := a.writesDirect(r.Context(), c, p) && !flag("propose")
	plan, good := a.replacePlan(w, r, p, tx, o, direct)
	if !good {
		return
	}
	okDiff(w, replaceView(plan, direct))
}

func (a *API) replaceApply(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, good := a.replaceFor(w, r, c)
	if !good {
		return
	}
	var in replaceIn
	if !decodeBody(w, r, &in) {
		return
	}
	if in.BaseTx == 0 {
		fail(w, http.StatusUnprocessableEntity, "base_required", "Falta base_tx: el @N de la vista previa (GET …/replace). No se escribió nada.")
		return
	}
	if in.Files != nil && len(in.Files) == 0 { // «ninguno» no puede leerse como «todos»
		fail(w, http.StatusUnprocessableEntity, "invalid", "files va vacío: quítalo para cambiar todo lo de la vista previa. No se escribió nada.")
		return
	}
	if in.Propose {
		r = r.WithContext(context.WithValue(r.Context(), proposeOnly{}, true))
	}
	direct := a.writesDirect(r.Context(), c, p)
	o := in.options()
	plan, good := a.replacePlan(w, r, p, in.BaseTx, o, direct)
	if !good {
		return
	}
	switch {
	case plan.Incomplete != "":
		fail(w, http.StatusUnprocessableEntity, "too_many_files", plan.Incomplete+" No se escribió nada.")
		return
	case len(plan.Files) == 0:
		fail(w, http.StatusUnprocessableEntity, "nothing_to_change", "No hay nada que reemplazar en @"+strconv.FormatUint(plan.Tx, 10)+". No se escribió nada.")
		return
	}
	if room, ok := r.Context().Value(batchRoom{}).(int); ok && len(plan.Files) > room {
		fail(w, http.StatusUnprocessableEntity, "too_many_files", reemplazo.OverBatchCap)
		return
	}
	// Lo elegido en la vista previa tiene que estar entero: aplicar solo una parte sin decirlo engaña.
	for _, f := range in.Files {
		if !slices.ContainsFunc(plan.Files, func(x reemplazo.File) bool { return x.Path == f }) {
			fail(w, http.StatusUnprocessableEntity, "invalid_paths", "En "+f+" no hay nada que reemplazar en @"+strconv.FormatUint(plan.Tx, 10)+". No se escribió nada.")
			return
		}
	}
	say := a.accountLanguage(r, c)
	motive := strings.TrimSpace(in.Motive)
	if motive == "" {
		motive = o.MotiveEn(say)
	}
	out := commitFor(plan.Tx, motive, plan.Changes()...)
	out.Notes, out.AllowSecrets = replaceNotes(say, in.Notes, plan), in.AllowSecrets
	a.commitKept(w, r, c, out)
}

// inAccountLanguage es ctx en el idioma de quien llama, para lo que se escribe para que lo lea él (el encargo).
func (a *API) inAccountLanguage(ctx context.Context, r *http.Request, c caller) context.Context {
	return idioma.Con(ctx, string(a.LanguageOf(ctx, c.actor.ID, r.Header.Get("Accept-Language"))))
}

// accountLanguage es el contexto de lo que se guarda a nombre de quien llama: en el idioma de su cuenta.
func (a *API) accountLanguage(r *http.Request, c caller) context.Context {
	return idioma.Con(r.Context(), string(a.LanguageOf(r.Context(), c.actor.ID, r.Header.Get("Accept-Language"))))
}

// replaceNotes añade a las notas de quien pide de dónde salió el cambio, para quien lo revisa.
func replaceNotes(ctx context.Context, notes string, plan reemplazo.Plan) string {
	line := textos.ProyectoBaseBReemplazarNota.T(ctx, plan.Matches, len(plan.Files), plan.Tx)
	if notes = strings.TrimSpace(notes); notes == "" {
		return line
	}
	return notes + "\n\n" + line
}

// commitKept es commitBuilt conservando el modo que cada archivo ya tiene.
func (a *API) commitKept(w http.ResponseWriter, r *http.Request, c caller, in commitIn) {
	body, err := json.Marshal(in)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo preparar el envío.")
		return
	}
	r.Body, r.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
	r.Header.Set("Content-Type", "application/json")
	a.commit(w, r, c, false)
}

func init() {
	text := []Param{
		{Name: "find", In: "query", Type: "string", Required: true, Desc: "Lo que se busca, de una sola línea (hasta 500 bytes): texto tal cual, o un patrón según `mode`."},
		{Name: "mode", In: "query", Type: "string", Desc: "`wildcard`: cada `*` es cualquier texto de la misma línea (hasta 8, con texto fijo al principio y al final). `regex`: expresión regular RE2, si la instalación las admite. En los dos, `with` puede usar `$1`…`$9` y `$$`."},
		{Name: "with", In: "query", Type: "string", Required: true, Desc: "Por qué se cambia; vacío quita lo buscado."},
		{Name: "ignore_case", In: "query", Type: "boolean", Desc: "Sin distinguir mayúsculas (por omisión sí se distinguen)."},
		{Name: "word", In: "query", Type: "boolean", Desc: "Solo como palabra entera."},
		{Name: "path", In: "query", Type: "string", Desc: "Solo estas rutas (repetible, hasta 20): `src/**`, `*.go`, `docs/`."},
		{Name: "exclude", In: "query", Type: "string", Desc: "Rutas que se dejan (repetible, hasta 20)."},
		{Name: "file", In: "query", Type: "string", Desc: "Solo estas rutas exactas (repetible)."},
		{Name: "base_tx", In: "query", Type: "string", Desc: "El @N sobre el que calcular; sin él, la punta."},
		{Name: "propose", In: "query", Type: "boolean", Desc: "Calcular con los topes de una propuesta."},
	}
	docs["GET "+projectGroup+"/replace"] = opDoc{Tag: tCodigo, Summary: "Vista previa de buscar y reemplazar", Perm: authz.ProjectPropose, Resp: replaceOut{}, Query: text,
		Desc: "Qué archivos cambiarían en el tronco principal al reemplazar un texto por otro, con el diff de cada uno. No escribe. Lee como una búsqueda: un hueco a la vez y el mismo tiempo por minuto. Los binarios no se miran; `skipped` dice lo que no se pudo mirar o no se cambia (`jig.toml`, archivos de claves, demasiado grandes). Si cambian más archivos o bytes de los que admite un envío, `incomplete` lo dice y hay que limitar las rutas."}
	docs["POST "+projectGroup+"/replace"] = opDoc{Tag: tTronco, Summary: "Aplicar buscar y reemplazar", Perm: authz.ProjectPropose, Body: replaceIn{}, Resp: commitOut{}, Status: 201,
		Desc: "Vuelve a calcular el reemplazo en `base_tx` (el de la vista previa, obligatorio) y lo escribe como **un solo cambio**: es un envío de `/commits`, con sus mismos permisos, zonas protegidas, claves, aprobaciones y topes. Sin `project.land`, con revisión exigida o con `propose: true`, queda como una propuesta. Si algún archivo que cambia se movió después de `base_tx`, 409 `conflict` y no se escribe nada. `files` limita a los elegidos. Sin `motive`, «Reemplazar «a» por «b»» en el idioma de la cuenta. Admite `Idempotency-Key`."}
}
