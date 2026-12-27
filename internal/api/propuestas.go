package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/escritura"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/md"
	"jighub/internal/presupuesto"
	"jighub/internal/proposals"
	"jighub/internal/reglaclaves"
	"jighub/internal/store"
	"jighub/internal/subidas"
	"jighub/internal/tokens"
	"jighub/internal/tope"
)

// API de Propuestas: /api/v1/projects/{org}/{project}/proposals. Leer = project.read; proponer y actualizar, cerrar o reabrir la
// propia = project.propose (un «token de propuesta» lleva solo ese permiso); unir = project.land. Es la misma lógica que la web.
// Proponer desde un derivado (`source`) pide además leer el derivado (propuestas_origen.go).

// ProposalTools son los servicios de la API de propuestas; se conectan con SetProposals porque nacen después que la API.
type ProposalTools struct {
	Props *proposals.Service
}

// SetProposals registra las rutas de propuestas.
func (a *API) SetProposals(t ProposalTools) {
	a.prop = t
	a.suggestionRoutes() // propuestas_sugerencias.go
	a.handle("GET /api/v1/proposals", a.any(a.propSearch))
	a.handle("GET /api/v1/user/waiting", a.need(a.waitingForMe)) // espera_por_mi.go
	a.handle("PUT /api/v1/user/waiting/snooze", a.need(a.snoozeWaiting))
	a.handle("DELETE /api/v1/projects/{org}/{project}/review-queue", a.need(a.reviewDecline))
	a.handle("GET /api/v1/proposal-sources", a.need(a.propSources)) // propuestas_origen.go
	b := "/api/v1/projects/{org}/{project}/proposals"
	a.handle("POST "+b+"/import", a.need(a.propImport))
	a.handle("POST "+projectGroup+"/changes/{tx}/import-comments", a.need(a.changeImport)) // propuestas_importar.go
	a.handle("GET "+b, a.any(a.propList))
	a.handle("POST "+b, a.need(a.propCreate))
	a.handle("GET "+b+"/settings", a.need(a.propSettingsGet))
	a.handle("PUT "+b+"/settings", a.need(a.propSettingsPut))
	a.handle("GET "+b+"/{number}", a.any(a.propGet))
	a.handle("GET "+b+"/{number}/diff", a.any(a.propDiff))                    // propuestas_diff.go
	a.handle("GET "+b+"/{number}/review-summary", a.any(a.propReviewSummary)) // resumen_revision.go
	a.handle("GET "+b+"/{number}/file", a.need(a.propFile))                   // propuestas_archivo.go
	a.handle("GET "+b+"/{number}/viewed", a.need(a.propViewedGet))            // propuestas_vistos.go
	a.handle("PUT "+b+"/{number}/viewed", a.need(a.propViewedPut))
	a.handle("PATCH "+b+"/{number}", a.need(a.propPatch))
	a.handle("POST "+b+"/{number}/versions", a.need(a.propRevise))
	a.handle("POST "+b+"/{number}/close", a.need(a.propClose))
	a.handle("POST "+b+"/{number}/reopen", a.need(a.propReopen))
	a.handle("POST "+b+"/{number}/revert", a.need(a.propUndo))            // propuestas_deshacer.go
	a.handle("POST "+b+"/{number}/approve-run", a.need(a.propApproveRun)) // propuestas_pruebas.go
	a.handle("POST "+b+"/{number}/ready", a.need(a.propReady(true)))
	a.handle("POST "+b+"/{number}/draft", a.need(a.propReady(false)))
	a.handle("POST "+b+"/{number}/unstack", a.need(a.propUnstack)) // propuestas_cadena.go
	a.handle("GET "+b+"/{number}/missing", a.any(a.propMissing))   // propuestas_falta.go
	a.handle("GET "+b+"/{number}/split", a.any(a.propSplitFiles))  // propuestas_repartir.go
	a.handle("POST "+b+"/{number}/split", a.need(a.propSplit))
	a.handle("PATCH "+b+"/{number}/labels", a.need(a.propLabelsPatch)) // etiquetas_juntas.go
	a.handle("PUT "+b+"/{number}/labels/{label}", a.need(a.propLabelPut))
	a.handle("DELETE "+b+"/{number}/labels/{label}", a.need(a.propLabelDelete))
	a.handle("POST "+b+"/{number}/merge", a.need(a.propMerge))
	a.handle("POST "+b+"/{number}/auto-merge", a.need(a.propAutoMerge))
	a.handle("DELETE "+b+"/{number}/auto-merge", a.need(a.propAutoMergeCancel))
	a.handle("GET "+b+"/{number}/backports", a.any(a.propBackportsGet)) // llevar_al_unir.go
	a.handle("POST "+b+"/{number}/backports", a.need(a.propBackportsPost))
	a.handle("DELETE "+b+"/{number}/backports", a.need(a.propBackportsDelete))
	a.handle("GET "+b+"/{number}/verdicts", a.any(a.propVerdicts))
	a.handle("POST "+b+"/{number}/verdicts", a.need(a.propVerdictPost))
	a.handle("DELETE "+b+"/{number}/verdicts", a.need(a.propVerdictWithdraw))
	a.handle("POST "+b+"/{number}/verdicts/{id}/dismiss", a.need(a.propVerdictDismiss))
	a.handle("GET "+b+"/{number}/comments", a.any(a.propComments))
	a.handle("POST "+b+"/{number}/comments", a.need(a.propComment))
	a.handle("GET "+b+"/{number}/comments/{id}", a.any(a.propCommentGet))              // comentarios_leer.go
	a.handle("PATCH "+b+"/{number}/comments/{id}", a.need(a.propCommentEdit))          // comentarios_editar.go
	a.handle("DELETE "+b+"/{number}/comments/{id}", a.need(a.propCommentDelete))       // comentarios_borrar.go
	a.handle("PUT "+b+"/{number}/comments/{id}/resolved", a.need(a.propResolve(true))) // propuestas_hilos.go
	a.handle("DELETE "+b+"/{number}/comments/{id}/resolved", a.need(a.propResolve(false)))
	a.handle("GET "+b+"/{number}/assignees", a.any(a.propAssignees)) // propuestas_asignados.go
	a.handle("POST "+b+"/{number}/assignees", a.need(a.propAssign))
	a.handle("DELETE "+b+"/{number}/assignees/{user}", a.need(a.propUnassign))
	a.handle("PUT "+b+"/{number}/milestone", a.need(a.propSetMilestone))   // hito_propuesta.go
	a.handle("GET "+b+"/{number}/dependencies", a.any(a.propDependencies)) // propuestas_depende.go
	a.handle("PUT "+b+"/{number}/dependencies/{on}", a.need(a.propDependency(true)))
	a.handle("DELETE "+b+"/{number}/dependencies/{on}", a.need(a.propDependency(false)))
	a.handle("GET "+b+"/{number}/reviewers", a.any(a.propReviewers))
	a.handle("POST "+b+"/{number}/reviewers", a.need(a.propAskReview))
	a.handle("DELETE "+b+"/{number}/reviewers/{user}", a.need(a.propDropReview))
	a.handle("GET "+b+"/{number}/suggested-reviewers", a.need(a.propSuggestedReviewers)) // propuestas_sugeridos.go
	a.handle("GET "+b+"/{number}/my-files", a.need(a.propMyFiles))                       // mis_archivos.go
	a.handle("PUT "+b+"/{number}/subscription", a.need(a.propSubscribe))
	a.handle("DELETE "+b+"/{number}/subscription", a.need(a.propUnsubscribe))
}

type propFileIn struct {
	Path          string `json:"path"`
	Content       string `json:"content,omitempty"`
	ContentBase64 string `json:"content_base64,omitempty"`
	Delete        bool   `json:"delete,omitempty"`
	Executable    bool   `json:"executable,omitempty"`
}

type propIn struct {
	Title  string   `json:"title"`
	Body   string   `json:"body"`
	BaseTx uint64   `json:"base_tx"`
	Patch  string   `json:"patch"`
	Files  fileList `json:"files"`
	Note   string   `json:"note"`
	Draft  bool     `json:"draft"` // al crear: subirla como borrador
	// On abre la propuesta sobre otra del mismo proyecto que aún no entró (encadenada). Solo al crear.
	On int `json:"on,omitempty"`
	// Template solo vale al crear: con `body` vacío, la descripción es el texto de esa plantilla (`contributing`).
	Template string `json:"template,omitempty"`
	// Source propone desde un derivado: el cambio sale de él y no se mandan `files` ni `patch`.
	Source *propSourceIn `json:"source,omitempty"`
	// AllowSecrets confirma las rutas de un 422 `possible_secret`, como en `POST …/commits`.
	AllowSecrets []string `json:"allow_secrets,omitempty"`
}

// fileList corta mientras decodifica: 12 MiB de `[{},{},…]` son millones de elementos y cientos de MiB si se decodifica entero.
type fileList []propFileIn

// errTooManyFiles es una lista `files` con más entradas de las que caben: un renombrado son dos.
type errTooManyFiles struct{ got int }

func (e errTooManyFiles) Error() string {
	most := proposals.CurrentLimits().Files
	return fmt.Sprintf("Una propuesta admite hasta %d archivos (%d entradas en `files`: un renombrado son dos) y llegan %d entradas: sobran %d.", most, 2*most, e.got, e.got-2*most)
}

func (l *fileList) UnmarshalJSON(b []byte) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	tok, err := dec.Token()
	if err != nil || tok == nil { // null
		return err
	}
	if tok != json.Delim('[') {
		return shapeError{"files", "una lista"}
	}
	*l = (*l)[:0]
	for most := 2 * proposals.CurrentLimits().Files; dec.More(); {
		if len(*l) >= most { // se cuentan sin guardarlas, para decir cuántas sobran
			got := len(*l)
			for skip := (json.RawMessage)(nil); dec.More(); got++ {
				if err := dec.Decode(&skip); err != nil {
					return err
				}
			}
			return errTooManyFiles{got}
		}
		var f propFileIn
		if err := dec.Decode(&f); err != nil {
			return err
		}
		*l = append(*l, f)
	}
	return nil
}

// propVersionIn es el cuerpo de una versión nueva.
type propVersionIn struct {
	propIn
	Version int `json:"version"` // la versión de la que parte (`version` de la propuesta): si ya hay otra, no se sube
	// KeepRest: con `files`, lo que no vaya se conserva de la versión anterior en vez de salir de la propuesta.
	KeepRest bool `json:"keep_rest,omitempty"`
}

type mergeIn struct {
	Version int `json:"version"` // la versión revisada (`version` de la propuesta): si ya hay otra, no se une
	// Title es el título revisado; si ya es otro, no se une. Sin él, no se une si quien no puede unir lo cambió tras la versión.
	Title string `json:"title,omitempty"`
	// CloseFixes son los issues que quien une confirma cerrar ("3", "#3" u "otro#3"), de los que enseña `fixes`. Sin ella no se cierra ninguno.
	CloseFixes []string `json:"close_fixes,omitempty"`
	// OverrideReason es por qué se une aunque haya cambios pedidos (solo una persona, donde no se exige visto bueno).
	OverrideReason string `json:"override_reason,omitempty"`
}

// changesRequested son quienes pidieron cambios en lo que no se unió.
type changesRequested struct {
	By []string `json:"requested_by"`
}

type mergeFix struct {
	Number  int    `json:"number"`
	Project string `json:"project,omitempty"` // otro proyecto de la organización
	Title   string `json:"title"`
	Closes  bool   `json:"closes"`
	// HiddenText: el título lleva algo que la web no enseña.
	HiddenText bool `json:"hidden_text,omitempty"`
	project    uuid.UUID
}

type versionChanged struct {
	Seen    int      `json:"seen"`
	Version int      `json:"version"` // la de ahora
	Changed []string `json:"changed"` // rutas que no quedan igual en las dos
}

// proposalExists acompaña al 409 `proposal_exists`: la abierta del mismo origen.
type proposalExists struct {
	Number int `json:"number"`
}

type propJSON struct {
	// AlreadyOpen: solo al crear (200): ya estaba abierta y no se abrió otra.
	AlreadyOpen bool   `json:"already_open,omitempty"`
	Number      int    `json:"number"`
	Title       string `json:"title"`
	HiddenText  bool   `json:"hidden_text,omitempty"` // lleva algo que la web no enseña
	State       string `json:"state"`                 // open | draft | merged | closed
	Draft       bool   `json:"draft"`
	Version     int    `json:"version"`
	BaseTx      uint64 `json:"base_tx"`
	Author      string `json:"author"`
	AuthorKind  string `json:"author_kind"`
	Files       int    `json:"files"`
	Added       int    `json:"added"`
	Removed     int    `json:"removed"`
	MergedTx    uint64 `json:"merged_tx,omitempty"`
	MergedBy    string `json:"merged_by,omitempty"`
	Authorship  string `json:"authorship,omitempty"` // delegated: el land lleva a la autora y merged_by a quien lo unió
	// On es la propuesta sobre la que está hecha (encadenada): no entra antes que ella. Chain, en el detalle: la cadena entera.
	On    int        `json:"on,omitempty"`
	Chain *chainJSON `json:"chain,omitempty"`
	// SplitFrom y SplitInto, en el detalle: de cuál salió al repartirla y en cuáles se repartió.
	SplitFrom int   `json:"split_from,omitempty"`
	SplitInto []int `json:"split_into,omitempty"`
	// Dropped, al subir una versión: los archivos que tocaba la anterior y esta ya no. Cada versión es el cambio entero.
	Dropped []string `json:"dropped,omitempty"`
	// Milestone, en el detalle: su hito (propuestas sin hito no lo llevan).
	Milestone *propMilestoneJSON `json:"milestone,omitempty"`
	// DependsOn, en el detalle: las propuestas que tienen que entrar antes que esta (propuestas_depende.go).
	DependsOn []propDependencyJSON `json:"depends_on,omitempty"`
	// AwaitsRunApproval, en el detalle: sus pruebas no corren hasta que una persona apruebe correr las de esta versión.
	AwaitsRunApproval bool `json:"awaits_run_approval,omitempty"`
	// Comments, en el detalle: cuántos comentarios vivos tiene su conversación.
	Comments int `json:"comments,omitempty"`
	// Review y Check, en las listas y de una abierta: cómo va la revisión (request_changes, approve, approve_outdated o
	// agent_only) y la última comprobación (conflict, failed, pending o passed).
	Review string `json:"review,omitempty"`
	Check  string `json:"check,omitempty"`
	// Versions, en el detalle: las versiones subidas, de la más vieja a la actual.
	Versions []propVersionJSON `json:"versions,omitempty"`
	// Overlaps, en el detalle de una abierta: las otras abiertas que tocan algún archivo de su versión actual (hasta 20).
	Overlaps     []overlapJSON `json:"overlaps,omitempty"`
	MoreOverlaps bool          `json:"more_overlaps,omitempty"`
	// PendingApproval es la aprobación de zona (`A3`) que retiene el land de «unir»; entra sola cuando jig la aprueba.
	PendingApproval string    `json:"pending_approval,omitempty"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
	URL             string    `json:"url"`
	Body            string    `json:"body,omitempty"` // solo en el detalle
	// TextVersion y Labels, en el detalle: la marca del título y el texto (`text_version` en PATCH) y las etiquetas puestas.
	TextVersion string      `json:"text_version,omitempty"`
	Labels      []labelJSON `json:"labels,omitempty"`
	Changes     []propChg   `json:"changes,omitempty"`
	Checks      []propChk   `json:"checks,omitempty"`
	// Fixes, en el detalle de una propuesta abierta: los issues que su texto pide cerrar y si `closes` al unirla quien pregunta.
	Fixes []mergeFix `json:"fixes,omitempty"`
	// AutoMerge, en el detalle: está pedido que se una sola cuando pase la verificación previa.
	AutoMerge *autoMergeJSON `json:"auto_merge,omitempty"`
	// AutoMergePending, en las listas y en el detalle: espera para unirse sola. No dice quién lo pidió.
	AutoMergePending bool `json:"auto_merge_pending,omitempty"`
	// Source, en el detalle y solo para quien puede leer ese proyecto: de dónde salió (por ejemplo, un derivado).
	Source *propOriginJSON `json:"source,omitempty"`
	// OriginMoved, en el detalle y solo para quien puede traer a la copia de la que salió: el original avanzó y choca con ella.
	OriginMoved *originMovedJSON `json:"origin_moved,omitempty"`
	// MyReviewedVersion, en el detalle con sesión: la última versión en la que quien pregunta comentó una línea.
	MyReviewedVersion int `json:"my_reviewed_version,omitempty"`
	// Subscription, en el detalle con sesión: subscribed, muted o muted_all; no va si quien pregunta no tiene nada.
	Subscription string `json:"subscription,omitempty"`
	// Incomplete, en el detalle y en las listas: las partes que no se pudieron leer. Que no vengan no dice que no haya.
	Incomplete []string `json:"incomplete,omitempty"`
}

type overlapJSON struct {
	Number int      `json:"number"`
	Title  string   `json:"title"`
	Author string   `json:"author"`
	Draft  bool     `json:"draft,omitempty"`
	Files  []string `json:"files"`
}

type propOriginJSON struct {
	Project string `json:"project"`         // organización/proyecto
	Trunk   string `json:"trunk,omitempty"` // sin él, `principal`
	From    uint64 `json:"from"`
	To      uint64 `json:"to"`
	// NewVersionCommand: solo para quien la propuso: la orden de jh que sube otra versión desde ese derivado.
	NewVersionCommand string `json:"new_version_command,omitempty"`
}

type originMovedJSON struct {
	Derived string   `json:"derived"` // organización/proyecto al que traer (GET y POST …/upstream)
	Behind  uint64   `json:"behind"`  // cambios del original que le faltan
	Paths   []string `json:"paths"`   // los que chocan
}

type propChg struct {
	Path    string `json:"path"`
	Op      string `json:"op"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
	Binary  bool   `json:"binary,omitempty"`
	Diff    string `json:"diff,omitempty"`   // solo del archivo pedido con ?diff=ruta
	Note    string `json:"note,omitempty"`   // por qué no hay diff de un texto que cambió, o de dónde sale
	Purged  bool   `json:"purged,omitempty"` // quien pagaba la copia la borró: el diff se rearma desde el tronco
	// HiddenLines y SpaceOnly, con `ignore_space` en el archivo pedido (diff_espacios.go).
	HiddenLines int  `json:"hidden_lines,omitempty"`
	SpaceOnly   bool `json:"space_only,omitempty"`
}

type propChk struct {
	Name   string `json:"name"`
	State  string `json:"state"`
	Detail string `json:"detail"`
	// Conflicts son los archivos que no entran limpios, en la comprobación «aplica» que falla.
	Conflicts []propClash `json:"conflicts,omitempty"`
}

type propClash struct {
	Path string `json:"path"`
	Why  string `json:"why"`
	// Txs son los @N de principal que lo cambiaron; no va si no se sabe.
	Txs []uint64 `json:"txs,omitempty"`
}

// needsUpdate es `error.details` de un 409 `needs_update`: dónde choca y qué hacer.
type needsUpdate struct {
	Tip uint64 `json:"tip"`
	// ClashesAt es el cambio de la propuesta (`tronco@N`) en el que jig paró la unión.
	ClashesAt string      `json:"clashes_at,omitempty"`
	Conflicts []propClash `json:"conflicts"`
	Next      string      `json:"next"`
}

func clashesJSON(in []proposals.Clash) []propClash {
	var out []propClash
	for _, c := range in {
		out = append(out, propClash{Path: c.Path, Why: c.Why, Txs: c.Txs})
	}
	return out
}

func (a *API) propView(base string, p proposals.Proposal) propJSON {
	return propJSON{
		AlreadyOpen: p.AlreadyOpen,
		Number:      p.Number, Title: p.Title, HiddenText: hiddenLines(p.Title), State: p.Visible(), Draft: p.Draft && p.State == proposals.StateOpen, PendingApproval: p.PendingApproval, Version: p.Rev, BaseTx: p.BaseTx, Author: p.Author.Handle, AuthorKind: p.Author.Kind,
		Files: p.Files, Added: p.Added, Removed: p.Removed, MergedTx: p.MergedTx, MergedBy: p.MergedBy, Authorship: p.Authorship, On: p.Below,
		CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt, URL: base + "/propuestas/" + strconv.Itoa(p.Number),
	}
}

func (a *API) failProp(w http.ResponseWriter, err error) {
	var need *proposals.ErrNeedsUpdate
	var user *proposals.Error
	var moved *proposals.ErrVersionChanged
	var mem *tope.MemoryError
	var shut *jigd.ClosedGate
	var asked *proposals.ErrChangesRequested
	var braked *presupuesto.Braked
	var open *proposals.AlreadyOpenError
	switch {
	case errors.As(err, &open): // antes que el error de usuario, que también lo es
		failDetails(w, http.StatusConflict, "proposal_exists", err.Error(), proposalExists{Number: open.Number})
	case conv.IsHeld(err):
		failHeld(w, err)
	case failHalted(w, err):
	case errors.As(err, &braked):
		fail(w, http.StatusForbidden, "budget_exhausted", braked.Reason)
	case errors.As(err, &asked): // antes que el error de usuario, que también lo es
		failDetails(w, http.StatusConflict, "changes_requested", err.Error(), changesRequested{By: asked.Who})
	case errors.As(err, &shut):
		fail(w, http.StatusForbidden, "cannot_land_now", shut.Motivo)
	case errors.Is(err, proposals.ErrReceiveOnly): // antes que el error de usuario, que también lo es
		fail(w, http.StatusConflict, authz.ReceiveOnlyCode, err.Error())
	case errors.Is(err, md.ErrUnavailable):
		failLimit(w, err)
	case errors.As(err, &mem):
		mem.SetHeader(w.Header())
		code := "server_busy"
		if mem.TooBig {
			code = "too_large"
		}
		fail(w, mem.Status(), code, mem.UserMessage())
	case errors.As(err, &user) && user.Busy:
		tope.SetRetryAfter(w.Header(), user.Retry)
		fail(w, http.StatusServiceUnavailable, "server_busy", err.Error())
	case errors.As(err, &user) && user.Retry > 0:
		tope.SetRetryAfter(w.Header(), user.Retry)
		fail(w, http.StatusTooManyRequests, "rate_limited", err.Error())
	case errors.As(err, &user) && user.Forbidden:
		fail(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.As(err, &moved):
		failDetails(w, http.StatusConflict, "version_changed", err.Error(), versionChanged{Seen: moved.Seen, Version: moved.Current, Changed: append([]string{}, moved.Paths...)})
	case errors.Is(err, proposals.ErrConfirmPrivate):
		failDetails(w, http.StatusUnprocessableEntity, "confirm_private_required", err.Error(), withSet(nil, "source.confirm_private", true))
	case errors.Is(err, proposals.ErrNotFound):
		fail(w, http.StatusNotFound, "not_found", noProposal)
	case errors.Is(err, proposals.ErrNotYourReviewRequest), errors.Is(err, proposals.ErrAgentRelaxReview), errors.Is(err, proposals.ErrAgentOwnersRule), errors.Is(err, proposals.ErrAgentPathRules), errors.Is(err, proposals.ErrAgentReminderRule), errors.Is(err, proposals.ErrAgentResolvedRule), errors.Is(err, proposals.ErrAgentStaleRule):
		fail(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.As(err, &need):
		failDetails(w, http.StatusConflict, "needs_update", err.Error(),
			needsUpdate{Tip: need.Tip, ClashesAt: need.At, Conflicts: clashesJSON(need.Clashes), Next: proposals.NextStep})
	case errors.Is(err, conv.ErrLocked):
		fail(w, http.StatusForbidden, "locked", err.Error())
	case errors.Is(err, conv.ErrStale):
		failTextChanged(w)
	case errors.Is(err, proposals.ErrTitleChanged):
		failConflict(w, "title_changed", err)
	case proposals.IsUserError(err):
		failField(w, http.StatusUnprocessableEntity, "invalid", err.Error(), err)
	case jigd.MaybeDone(err): // la escritura salió hacia jig y no hubo respuesta: no se dice que no se hizo
		fail(w, http.StatusBadGateway, "unknown_outcome", jigd.Plain(err))
	case errors.Is(err, authz.ErrDiskFull):
		fail(w, http.StatusServiceUnavailable, "disk_full", authz.DiskFullMessage)
	case errors.Is(err, jigd.ErrUnavailable):
		fail(w, http.StatusServiceUnavailable, "unavailable", jigd.Plain(err))
	default:
		fail(w, http.StatusBadGateway, "server_error", "No se pudo completar la operación.")
	}
}

func (a *API) projectBase(orgSlug, projSlug string) string {
	return strings.TrimRight(a.d.BaseURL, "/") + "/" + orgSlug + "/" + projSlug
}

func (a *API) propList(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	state := r.URL.Query().Get("state")
	if !knownChoice(w, http.StatusUnprocessableEntity, "invalid", "state", state,
		[]string{proposals.StateOpen, proposals.StateDraft, proposals.StateMerged, proposals.StateClosed, "all"}) {
		return
	}
	if state == "all" {
		state = ""
	} else if state == "" {
		state = proposals.StateOpen
	}
	limit, cursor, good := params(w, r)
	if !good {
		return
	}
	// Una de más dice si queda otra página.
	filter := proposals.ListFilter{State: state, Author: r.URL.Query().Get("author"), Q: r.URL.Query().Get("q"), Me: c.actor.Handle}
	items, err := a.prop.Props.ListAfter(r.Context(), p, filter, cursor, limit+1)
	if errors.Is(err, proposals.ErrCursor) {
		fail(w, http.StatusBadRequest, "invalid_cursor", "El cursor no es válido: pide la lista desde el principio.")
		return
	} else if err != nil {
		a.failProp(w, err)
		return
	}
	more := len(items) > limit
	items = items[:min(len(items), limit)]
	out := make([]propJSON, 0, len(items))
	member := a.member(r.Context(), c, p)
	waiting, err := a.prop.Props.AutoMergesOf(r.Context(), p, items)
	if err != nil {
		a.failProp(w, err)
		return
	}
	for _, it := range items {
		it.PendingApproval = authz.MembersOnly(member, it.PendingApproval)
		j := a.propView(a.projectBase(org.Slug, p.Slug), it)
		j.AutoMergePending = waiting[it.ID]
		out = append(out, j)
	}
	pg := Page[propJSON]{Data: out}
	if more {
		next := encodeCursor(proposals.CursorOf(filter, items[len(items)-1]))
		pg.NextCursor = &next
		setNextLink(w, r, next)
	}
	views := make(map[uuid.UUID]*propJSON, len(items))
	for i := range pg.Data {
		views[items[i].ID] = &pg.Data[i]
	}
	a.propMarks(r.Context(), p, items, views)
	ok(w, pg)
}

func (a *API) propFor(w http.ResponseWriter, r *http.Request, c caller) (propJSON, proposals.Proposal, bool) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return propJSON{}, proposals.Proposal{}, false
	}
	n, err := strconv.Atoi(r.PathValue("number"))
	if err != nil || n < 1 {
		fail(w, http.StatusNotFound, "not_found", "No existe esa propuesta.")
		return propJSON{}, proposals.Proposal{}, false
	}
	pr, err := a.prop.Props.Get(r.Context(), p, n)
	if err != nil {
		a.failProp(w, err)
		return propJSON{}, proposals.Proposal{}, false
	}
	j := a.propView(a.projectBase(org.Slug, p.Slug), pr)
	j.PendingApproval = authz.MembersOnly(a.member(r.Context(), c, p), j.PendingApproval)
	return j, pr, true
}

func (a *API) propGet(w http.ResponseWriter, r *http.Request, c caller) {
	j, pr, good := a.propFor(w, r, c)
	if !good {
		return
	}
	_, p, cp, _ := a.projectFor(w, r, c)
	trim, good := trimOf(w, r)
	if !good {
		return
	}
	var chainErr error
	if j.Chain, chainErr = a.chainOf(r.Context(), p, pr); chainErr != nil {
		a.failProp(w, chainErr)
		return
	}
	var splitErr error
	if j.SplitFrom, j.SplitInto, splitErr = a.prop.Props.Splits(r.Context(), p, pr); splitErr != nil {
		a.failProp(w, splitErr)
		return
	}
	if r.URL.Query().Get("diff") != "" { // antes de leer nada guardado, como la web; dura hasta que la respuesta sale
		ctx, release, err := a.prop.Props.ReserveView(r.Context(), pr)
		if err != nil {
			a.failProp(w, err)
			return
		}
		r = hold(w, r, ctx, 0, release)
	}
	auto, err := a.autoMergeView(r.Context(), c, p, pr)
	falta(r.Context(), &j.Incomplete, "la unión pedida", err)
	j.AutoMerge, j.AutoMergePending = auto, auto != nil
	if !c.actor.IsAnonymous() { // si no se puede leer, el campo no va
		if seen, err := a.prop.Props.LastReviewed(r.Context(), p, store.User{ID: c.actor.ID}, pr.Number); err == nil {
			j.MyReviewedVersion = seen[pr.Number].Line
		}
		if f, err := a.prop.Props.FollowState(r.Context(), p, pr.Number, c.actor.ID); err == nil {
			j.Subscription = f.State
		}
	}
	if a.t.Conv != nil {
		d, err := a.t.Conv.Description(r.Context(), proposals.Subject(cp, pr.Number))
		if falta(r.Context(), &j.Incomplete, "el texto", err); err == nil {
			j.Body, j.TextVersion = d.Raw, textVersion(j.Title, d.Raw)
			j.HiddenText = j.HiddenText || hiddenMarkdown(j.Body, d.HTML)
		}
		sub := proposals.Subject(cp, pr.Number)
		n, err := a.t.Conv.Counts(r.Context(), sub.Project, sub.Kind, []string{sub.Key})
		falta(r.Context(), &j.Incomplete, "los comentarios", err)
		j.Comments = n[sub.Key]
	}
	if o := a.originOf(r, c, p, pr); o != nil {
		j.Source = &propOriginJSON{Project: o.Project, Trunk: o.Trunk, From: o.From, To: o.To, NewVersionCommand: o.NextVersion}
	}
	j.Labels, err = a.propLabels(r.Context(), cp, pr.Number)
	falta(r.Context(), &j.Incomplete, "las etiquetas", err)
	j.Milestone, err = a.propMilestoneOf(r.Context(), p, cp, pr.Number)
	falta(r.Context(), &j.Incomplete, "el hito", err)
	deps, err := a.dependenciesOf(r.Context(), pr)
	falta(r.Context(), &j.Incomplete, "las dependencias", err)
	j.DependsOn = deps.DependsOn
	j.AwaitsRunApproval = a.prop.Props.NeedsRunApproval(r.Context(), p, pr)
	j.Versions, err = a.propVersions(r.Context(), pr)
	falta(r.Context(), &j.Incomplete, "las versiones", err)
	others, more, err := a.prop.Props.Overlaps(r.Context(), pr)
	falta(r.Context(), &j.Incomplete, "los solapes con otras propuestas", err)
	for _, o := range others {
		j.Overlaps = append(j.Overlaps, overlapJSON{Number: o.Number, Title: o.Title, Author: o.Author, Draft: o.Draft, Files: o.Files})
	}
	j.MoreOverlaps = more
	// La lista no carga contenidos ni diffs; se trae solo el diff que se pide.
	cs, err := a.prop.Props.Files(r.Context(), pr, 0)
	if falta(r.Context(), &j.Incomplete, "los cambios", err); err == nil {
		for _, ch := range cs {
			one := propChg{Path: ch.Path, Op: ch.Op, Added: ch.Added, Removed: ch.Removed, Binary: ch.Binary, Purged: ch.Purged}
			if ch.NotCompared() {
				one.Note = proposals.NotComparedNote
			}
			if ch.ModeOnly() {
				one.Note = proposals.ModeNote(ch.Executable)
			}
			if ch.Path == r.URL.Query().Get("diff") {
				full, found, err := a.prop.Props.File(r.Context(), p, pr, ch.Path, !c.actor.IsAnonymous())
				if err != nil { // sin nota, un diff vacío parecería «sin cambios»
					one.Note = "No se pudo leer el diff ahora. Vuelve a pedirlo en unos segundos."
				} else if found {
					one.Diff, one.HiddenLines, one.SpaceOnly = trim.file(full.Diff)
					switch {
					case full.Missing != "":
						one.Note = full.Missing
					case full.Shifted:
						one.Note = proposals.ShiftedNote
					case full.Purged && full.NotCompared():
						one.Note = proposals.NotComparedNote
					}
				}
			}
			one.Note = said(w, one.Note)
			j.Changes = append(j.Changes, one)
		}
	}
	cks, err := a.prop.Props.Checks(r.Context(), p, pr)
	var busy *tope.MemoryError
	if errors.As(err, &busy) {
		a.failProp(w, err)
		return
	}
	if falta(r.Context(), &j.Incomplete, "las comprobaciones", err); err == nil {
		j.OriginMoved = a.originMoved(r, c, p, pr, cks)
		in := a.accountLanguage(r, c)
		for _, ck := range proposals.ForViewer(cks, pr, a.member(r.Context(), c, p)) {
			ck = ck.In(in)
			j.Checks = append(j.Checks, propChk{Name: ck.Name, State: ck.State, Detail: ck.Detail, Conflicts: clashesJSON(ck.Clashes)})
		}
	}
	if pr.State == proposals.StateOpen {
		u, _ := a.d.Q.GetUser(r.Context(), c.actor.ID) // sin cuenta no cierra nada
		if j.Fixes, err = a.mergeFixes(r.Context(), c, p, pr, u); err != nil {
			a.failProp(w, err)
			return
		}
	}
	if r.URL.Query().Get("diff") != "" {
		okDiff(w, j)
		return
	}
	ok(w, j)
}

// MaxProposalBody es el cuerpo más grande de una propuesta o versión: 12 MiB, o lo que pidan los topes subidos (base64 ocupa un
// tercio más). La capa web deja pasar ese mismo tamaño.
func MaxProposalBody() int64 { return max(12<<20, int64(proposals.CurrentLimits().Total)*3/2) }

// reserveBody recibe el cuerpo entero, con ritmo y plazo, y después aparta la memoria de leerlo y armarlo; la paga la cuenta
// del token (caller.signed). Lo que no dice ser JSON se rechaza antes, sin leerlo. Quien llama usa la petición devuelta y llama
// a la función al terminar.
func (a *API) reserveBody(w http.ResponseWriter, r *http.Request) (*http.Request, func(), bool) {
	if !subidas.OnlyType(r, "application/json") {
		w.Header().Set("Connection", "close")
		fail(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "Envía el cuerpo con Content-Type: application/json.")
		return r, nil, false
	}
	most := MaxProposalBody()
	got, err := tope.Receive(r.Context(), w, r.ContentLength, http.MaxBytesReader(w, r.Body, most))
	if err != nil {
		w.Header().Set("Connection", "close")
		var tooLarge *http.MaxBytesError
		var busy *tope.MemoryError
		if errors.As(err, &busy) {
			a.failProp(w, err)
		} else if errors.As(err, &tooLarge) {
			failTooBig(w, "El cuerpo pasa de "+strconv.FormatInt(MaxProposalBody()>>20, 10)+" MiB: repártelo en varias propuestas o súbelo con jig.", "proposal_body", tooLarge.Limit)
		} else {
			fail(w, http.StatusRequestTimeout, "too_slow", "El cuerpo llegaba demasiado despacio. Vuelve a enviarlo.")
		}
		return r, nil, false
	}
	ctx, release, err := proposals.ReserveBody(r.Context(), got.Size, most)
	if err != nil {
		_ = got.Close()
		a.failProp(w, err)
		return r, nil, false
	}
	r = r.WithContext(ctx)
	r.Body = io.NopCloser(got)
	return r, func() { release(); _ = got.Close() }, true
}

// inputOf lee el cuerpo sobre `out`, que ya trae la petición contada (proposals.Service.Admit). El int es `version`, que solo
// lee quien sube una versión nueva, el texto es `template`, que solo vale al crear, y *propSourceIn es `source`, que pone
// fromDerived cuando ya se volvió a comprobar quién llama.
func (a *API) inputOf(w http.ResponseWriter, r *http.Request, project string, out proposals.Input) (proposals.Input, int, string, *propSourceIn, bool) {
	var in propVersionIn
	var many errTooManyFiles
	pos := &posReader{r: r.Body}
	if err := json.NewDecoder(pos).Decode(&in); errors.As(err, &many) {
		failDetails(w, http.StatusUnprocessableEntity, "invalid", err.Error(), campoerr.Dato{Field: "files", Max: proposals.CurrentLimits().Files})
		return out, 0, "", nil, false
	} else if err != nil {
		badBody(w, r, &in, err, bodyRules{}, pos)
		return out, 0, "", nil, false
	}
	out.Title, out.Body, out.BaseTx, out.Note, out.Draft = in.Title, in.Body, in.BaseTx, in.Note, in.Draft
	out.RequireBase, out.KeepRest = true, in.KeepRest
	out.AllowSecrets = in.AllowSecrets
	out.On = in.On
	out.Patch = strings.ReplaceAll(in.Patch, "\r\n", "\n")
	for _, f := range in.Files {
		content := []byte(f.Content)
		if f.ContentBase64 != "" {
			b, err := base64.StdEncoding.DecodeString(f.ContentBase64)
			if err != nil {
				fail(w, http.StatusBadRequest, "invalid_request", "content_base64 de "+f.Path+" no es base64 válido.")
				return out, 0, "", nil, false
			}
			content = b
		}
		out.Files = append(out.Files, proposals.FileInput{Path: f.Path, Content: content, Delete: f.Delete, Executable: f.Executable})
	}
	// Lo propuesto se guarda y lo lee quien ve la propuesta: una clave se detiene aquí igual que al escribir.
	written := make([]escritura.Change, len(out.Files))
	for i, f := range out.Files {
		written[i] = escritura.Change{Path: f.Path, Content: f.Content, Delete: f.Delete}
	}
	rule := reglaclaves.For(r.Context(), a.t.JD, project).Since(escritura.Before(r.Context(), a.t.JD, project, out.BaseTx))
	if no := escritura.ProposalSecrets(rule, written, out.Patch, in.AllowSecrets); no != nil {
		failDetails(w, no.Status, no.Code, no.Msg, commitProblems{BaseTx: in.BaseTx, Paths: no.Paths, Problems: no.Problems})
		return out, 0, "", nil, false
	}
	return out, in.Version, strings.TrimSpace(in.Template), in.Source, true
}

// useProposalTemplate pone en la descripción vacía el texto de la plantilla pedida; la escrita no se toca. Responde el error y
// devuelve false si la plantilla no existe.
func (a *API) useProposalTemplate(w http.ResponseWriter, r *http.Request, c caller, p store.Project, slug string, in *proposals.Input) bool {
	if slug == "" {
		return true
	}
	if !a.can(r.Context(), c, authz.ProjectRead, p) { // la plantilla es un archivo del proyecto
		a.deny(w, r, c, authz.ProjectRead, "project", p.ID.String())
		return false
	}
	if a.com.Com == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "La capa de comunidad no está disponible.")
		return false
	}
	root, err := a.com.Com.RootFiles(r.Context(), p.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los archivos del proyecto.")
		return false
	}
	var names []string
	for _, t := range a.templatesFor(r.Context(), c, p, root) {
		names = append(names, t.Slug)
		if t.Slug == slug {
			if strings.TrimSpace(in.Body) == "" {
				in.Body = t.Body
			}
			return true
		}
	}
	has := "No trae ninguna: quita `template`."
	if len(names) > 0 {
		has = "Tiene: " + strings.Join(names, ", ") + ". Su texto: `templates` en `contributing` (terminal `jh propuesta plantilla`)."
	}
	failDetails(w, http.StatusUnprocessableEntity, "unknown_template", "El proyecto no tiene la plantilla «"+slug+"». "+has,
		campoerr.Dato{Field: "template", Expected: "una de `templates` en `contributing`", Allowed: names})
	return false
}

// uploading aparta un hueco de subida de la cuenta antes de leer el cuerpo (subidas.PorCuenta a la vez, con las de la web).
// stillMay repite, ya recibido el cuerpo, lo que se comprobó antes: recibirlo y esperar memoria puede tardar minutos, y entretanto
// se puede suspender la cuenta, revocar el token, quitar el permiso, archivar el proyecto o bloquear a quien llama. Devuelve quién
// llama y el proyecto como están ahora. Con false ya respondió.
func (a *API) stillMay(w http.ResponseWriter, r *http.Request, c caller, old store.Project, act authz.Action) (caller, store.Project, bool) {
	c, err := a.reauth(r, c)
	if errors.Is(err, tokens.ErrInvalidToken) {
		a.failStale(w, err)
		return c, old, false
	} else if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo validar el token.")
		return c, old, false
	}
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return c, old, false
	}
	switch {
	case p.ID != old.ID: // la dirección es hoy de otro proyecto
		fail(w, http.StatusNotFound, "not_found", "No existe ese proyecto o no tienes acceso.")
		return c, p, false
	case p.ArchivedAt.Valid:
		fail(w, http.StatusForbidden, codeArchived, msgArchived)
		return c, p, false
	case !a.can(r.Context(), c, act, p):
		a.deny(w, r, c, act, "project", p.ID.String())
		return c, p, false
	}
	err = a.d.Authz.Recheck(r.Context(), &c.actor.ID, act, authz.ProjectRes(p))
	if errors.Is(err, authz.ErrRevoked) {
		fail(w, http.StatusForbidden, "forbidden", err.Error())
		return c, p, false
	} else if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo comprobar tu permiso.")
		return c, p, false
	}
	return c, p, a.gateBlocked(w, r, c, p)
}

// reauth vuelve a validar el token de la petición: devuelve quién llama como está ahora.
func (a *API) reauth(r *http.Request, c caller) (caller, error) {
	scheme, raw, found := strings.Cut(r.Header.Get("Authorization"), " ")
	if !found || !strings.EqualFold(scheme, "Bearer") {
		return c, nil
	}
	again := a.d.Tokens.Authenticate
	if _, internal := r.Context().Value(internalKey{}).(internalCaller); internal { // MCP: la pone mcpsrv y el token es de su recurso
		again = a.d.Tokens.AuthenticateMCP
	}
	pr, err := again(r.Context(), strings.TrimSpace(raw), c.ip)
	if err != nil {
		return c, err
	}
	c.actor, c.token = pr.Actor, &pr
	return c, nil
}

func uploading(w http.ResponseWriter, c caller) (done func(), ok bool) {
	done, ok = subidas.Cuentas.Entrar(c.payer.String())
	if !ok {
		failUploads(w)
	}
	return done, ok
}

func (a *API) propCreate(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectPropose, p) {
		a.deny(w, r, c, authz.ProjectPropose, "project", p.ID.String())
		return
	}
	if err := a.prop.Props.TakesNew(r.Context(), p); err != nil { // antes de contar o leer nada
		a.failProp(w, err)
		return
	}
	if _, good = a.gateWrite(w, r, c, p, community.ActPropose); !good {
		return
	}
	done, good := uploading(w, c)
	if !good {
		return
	}
	defer done()
	u, err := a.d.Q.GetUser(r.Context(), c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	var counted proposals.Input // antes de leer el cuerpo: la petición cuenta aunque luego no sirva
	if err := a.prop.Props.Admit(r.Context(), p, u, &counted); err != nil {
		a.failProp(w, err)
		return
	}
	r, release, good := a.reserveBody(w, r)
	if !good {
		return
	}
	defer release()
	in, _, template, source, good := a.inputOf(w, r, p.JigdProject, counted)
	if !good {
		return
	}
	if c, p, good = a.stillMay(w, r, c, p, authz.ProjectPropose); !good {
		return
	}
	if !a.useProposalTemplate(w, r, c, p, template, &in) || !a.fromDerived(w, r, c, p, u, source, nil, &in) {
		return
	}
	pr, err := a.prop.Props.Create(r.Context(), p, u, in)
	if err != nil {
		a.failSuggestion(w, err) // un parche que cambia una clave se detiene ahí
		return
	}
	if !pr.AlreadyOpen {
		w.WriteHeader(http.StatusCreated)
	}
	_ = json.NewEncoder(w).Encode(a.propView(a.projectBase(org.Slug, p.Slug), pr))
}

// denyTouch niega cambiar una propuesta. A quien ya puede hacer act no le falta ese permiso: la propuesta no es suya.
func (a *API) denyTouch(w http.ResponseWriter, r *http.Request, c caller, act authz.Action, p store.Project, number int) {
	lead := ""
	if a.can(r.Context(), c, act, p) {
		lead, act = fmt.Sprintf("La propuesta #%d no es tuya: solo la cambia quien la propuso o quien puede entrar cambios al tronco. ", number), authz.ProjectLand
	}
	a.denyAfter(lead, w, r, c, act, "proposal", strconv.Itoa(number))
}

// canTouch dice si quien llama es la autora de la propuesta o puede hacer land.
func (a *API) canTouch(r *http.Request, c caller, pr proposals.Proposal, p store.Project) bool {
	return pr.Author.ID == c.actor.ID || a.d.Authz.Can(r.Context(), c.actor, authz.ProjectLand, authz.ProjectRes(p))
}

// propReopen reabre una propuesta cerrada; quién puede lo decide proposals.Reopening, igual que en la web.
func (a *API) propReopen(w http.ResponseWriter, r *http.Request, c caller) {
	_, pr, good := a.propFor(w, r, c)
	if !good {
		return
	}
	org, p, _, _ := a.projectFor(w, r, c)
	if !a.can(r.Context(), c, authz.ProjectPropose, p) && !a.can(r.Context(), c, authz.ProjectLand, p) {
		a.deny(w, r, c, authz.ProjectPropose, "proposal", strconv.Itoa(pr.Number))
		return
	}
	if !a.gateBlocked(w, r, c, p) {
		return
	}
	if err := a.prop.Props.TakesNew(r.Context(), p); err != nil && pr.State == proposals.StateClosed {
		a.failProp(w, err)
		return
	}
	re, err := a.prop.Props.Reopening(r.Context(), p, c.actor, pr)
	if err != nil {
		a.failProp(w, err)
		return
	}
	if !re.Allowed && pr.State == proposals.StateClosed {
		fail(w, http.StatusForbidden, "forbidden", re.Why)
		return
	}
	if err := a.prop.Props.Reopen(r.Context(), p, c.actor, pr.Number); err != nil {
		a.failProp(w, err)
		return
	}
	out, good := a.releida(w, r, p, pr.Number, "La propuesta se reabrió")
	if !good {
		return
	}
	ok(w, a.propView(a.projectBase(org.Slug, p.Slug), out))
}

func (a *API) propRevise(w http.ResponseWriter, r *http.Request, c caller) {
	_, pr, good := a.propFor(w, r, c)
	if !good {
		return
	}
	org, p, _, _ := a.projectFor(w, r, c)
	if !a.can(r.Context(), c, authz.ProjectPropose, p) || !a.canTouch(r, c, pr, p) {
		a.denyTouch(w, r, c, authz.ProjectPropose, p, pr.Number)
		return
	}
	if err := a.prop.Props.TakesNew(r.Context(), p); err != nil { // antes de contar o leer nada
		a.failProp(w, err)
		return
	}
	if !a.gateBlocked(w, r, c, p) {
		return
	}
	done, good := uploading(w, c)
	if !good {
		return
	}
	defer done()
	u, err := a.d.Q.GetUser(r.Context(), c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	var counted proposals.Input // antes de leer el cuerpo: la petición cuenta aunque luego no sirva
	if err := a.prop.Props.Admit(r.Context(), p, u, &counted); err != nil {
		a.failProp(w, err)
		return
	}
	r, release, good := a.reserveBody(w, r)
	if !good {
		return
	}
	defer release()
	in, version, template, source, good := a.inputOf(w, r, p.JigdProject, counted)
	if !good {
		return
	}
	if template != "" {
		failDetails(w, http.StatusUnprocessableEntity, "invalid", "`template` solo vale al crear una propuesta.",
			campoerr.Dato{Field: "template", Expected: "solo al crear"})
		return
	}
	if in.On != 0 {
		failDetails(w, http.StatusUnprocessableEntity, "invalid", "`on` solo vale al crear una propuesta.",
			campoerr.Dato{Field: "on", Expected: "solo al crear"})
		return
	}
	if c, p, good = a.stillMay(w, r, c, p, authz.ProjectPropose); !good {
		return
	}
	if !a.canTouch(r, c, pr, p) { // tampoco vale ya lo de poder unir con que se entró
		a.denyTouch(w, r, c, authz.ProjectPropose, p, pr.Number)
		return
	}
	if version <= 0 {
		failDetails(w, http.StatusUnprocessableEntity, "version_required", "Di en `version` de qué versión de la propuesta partiste.", versionRequired)
		return
	}
	if in.KeepRest && (source != nil || in.Patch != "") {
		failDetails(w, http.StatusUnprocessableEntity, "invalid", "`keep_rest` va con `files`: un parche o un derivado ya son el cambio entero.",
			campoerr.Dato{Field: "keep_rest", Expected: "solo con files"})
		return
	}
	if !a.fromDerived(w, r, c, p, u, source, pr.Source, &in) {
		return
	}
	in.Expect(version)
	before, beforeErr := a.prop.Props.Files(r.Context(), pr, 0) // solo para decir qué deja de estar
	out, err := a.prop.Props.AddRevision(r.Context(), p, u, pr.Number, in)
	if err != nil {
		a.failSuggestion(w, err)
		return
	}
	j := a.propView(a.projectBase(org.Slug, p.Slug), out)
	if now, err := a.prop.Props.Files(r.Context(), out, 0); err == nil && beforeErr == nil { // ya entró: sin esto, el campo no va
		j.Dropped = droppedPaths(before, now)
	}
	ok(w, j)
}

// droppedPaths son las rutas de la versión anterior que la nueva no toca; la que se renombró sigue estando.
func droppedPaths(before, now []proposals.Change) []string {
	still := map[string]bool{}
	for _, c := range now {
		still[c.Path], still[c.OldPath] = true, true
	}
	var out []string
	for _, c := range before {
		if !still[c.Path] {
			out = append(out, c.Path)
		}
	}
	return out
}

type propPatchIn struct {
	Title       *string `json:"title,omitempty"`
	Body        *string `json:"body,omitempty"`
	TextVersion *string `json:"text_version,omitempty"` // la del detalle: title y body solo se escriben si siguen siendo esos
}

// propPatch cambia el título o la descripción sin subir una versión; quién puede lo decide proposals.Rewrite, como en la web.
func (a *API) propPatch(w http.ResponseWriter, r *http.Request, c caller) {
	_, pr, good := a.propFor(w, r, c)
	if !good {
		return
	}
	org, p, _, _ := a.projectFor(w, r, c)
	if !a.can(r.Context(), c, authz.ProjectComment, p) || !a.canTouch(r, c, pr, p) {
		a.denyTouch(w, r, c, authz.ProjectComment, p, pr.Number)
		return
	}
	// Como comentar (límites e interruptor incluidos): el texto menciona y avisa.
	r, good = a.gateWrite(w, r, c, p, community.ActComment)
	if !good {
		return
	}
	var in propPatchIn
	if !readJSON(w, r, &in) {
		return
	}
	if c, p, good = a.stillMay(w, r, c, p, authz.ProjectComment); !good { // recibir el cuerpo puede tardar
		return
	}
	if !a.canTouch(r, c, pr, p) {
		a.denyTouch(w, r, c, authz.ProjectComment, p, pr.Number)
		return
	}
	u, err := a.d.Q.GetUser(r.Context(), c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	ctx := r.Context()
	if in.TextVersion != nil && (in.Title != nil || in.Body != nil) {
		if a.t.Conv == nil {
			failTextChanged(w) // sin la conversación no hay con qué comparar: no se escribe a ciegas
			return
		}
		_, _, cp, _ := a.projectFor(w, r, c)
		body, good := sameText(w, r, a.t.Conv, proposals.Subject(cp, pr.Number), pr.Title, *in.TextVersion)
		if !good {
			return
		}
		ctx = proposals.WithSeenTitle(conv.WithSeenText(ctx, body), pr.Title)
	}
	out, err := a.prop.Props.Rewrite(ctx, p, u, pr.Number, in.Title, in.Body)
	if err != nil {
		a.failProp(w, err)
		return
	}
	ok(w, a.propView(a.projectBase(org.Slug, p.Slug), out))
}

// propLabels son las etiquetas puestas en la propuesta n, para su detalle.
func (a *API) propLabels(ctx context.Context, cp conv.Project, n int) ([]labelJSON, error) {
	if a.t.Labels == nil {
		return nil, nil
	}
	key := strconv.Itoa(n)
	byKey, err := a.t.Labels.ForSubjects(ctx, cp, "proposal", []string{key})
	if err != nil {
		return nil, err
	}
	var out []labelJSON
	for _, l := range byKey[key] {
		out = append(out, labelJSON{Name: l.Name, Color: l.Color})
	}
	return out, nil
}

func (a *API) propLabelPut(w http.ResponseWriter, r *http.Request, c caller) {
	a.propLabel(w, r, c, true)
}

func (a *API) propLabelDelete(w http.ResponseWriter, r *http.Request, c caller) {
	a.propLabel(w, r, c, false)
}

// propLabelTarget es la propuesta a la que se le cambian etiquetas, con el permiso de la web (project.land).
func (a *API) propLabelTarget(w http.ResponseWriter, r *http.Request, c caller) (conv.Subject, bool) {
	_, pr, good := a.propFor(w, r, c)
	if !good {
		return conv.Subject{}, false
	}
	_, p, cp, _ := a.projectFor(w, r, c)
	if !a.can(r.Context(), c, authz.ProjectLand, p) {
		a.deny(w, r, c, authz.ProjectLand, "proposal", strconv.Itoa(pr.Number))
		return conv.Subject{}, false
	}
	if a.t.Labels == nil {
		fail(w, http.StatusNotFound, "not_found", "No existe esa etiqueta en el proyecto.")
		return conv.Subject{}, false
	}
	return proposals.Subject(cp, pr.Number), true
}

func (a *API) propLabelsPatch(w http.ResponseWriter, r *http.Request, c caller) {
	if sub, good := a.propLabelTarget(w, r, c); good {
		a.labelsChange(w, r, c, a.t.Labels, sub)
	}
}

// propLabel pone o quita una etiqueta.
func (a *API) propLabel(w http.ResponseWriter, r *http.Request, c caller, on bool) {
	sub, good := a.propLabelTarget(w, r, c)
	if !good {
		return
	}
	id, found := a.labelByName(r.Context(), sub.Project, r.PathValue("label"))
	if !found {
		fail(w, http.StatusNotFound, "not_found", "No existe esa etiqueta en el proyecto.")
		return
	}
	var err error
	if on {
		_, err = a.t.Labels.Apply(r.Context(), sub, id, c.convActor())
	} else {
		_, err = a.t.Labels.Remove(r.Context(), sub, id, c.convActor())
	}
	if err != nil {
		a.failConv(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// propCloseIn es el cuerpo opcional de cerrar una propuesta.
type propCloseIn struct {
	Spam bool `json:"spam,omitempty"` // cerrarla como spam: una persona que mantiene el proyecto
}

func (a *API) propClose(w http.ResponseWriter, r *http.Request, c caller) {
	_, pr, good := a.propFor(w, r, c)
	if !good {
		return
	}
	org, p, _, _ := a.projectFor(w, r, c)
	reason := a.prop.Props.CloseReasonFor(r.Context(), c.actor.ID, pr)
	if !a.can(r.Context(), c, authz.ProjectPropose, p) || (reason != proposals.ReasonAuthor && !a.d.Authz.Can(r.Context(), c.actor, authz.ProjectLand, authz.ProjectRes(p))) {
		a.deny(w, r, c, authz.ProjectPropose, "proposal", strconv.Itoa(pr.Number))
		return
	}
	if !a.gateBlocked(w, r, c, p) {
		return
	}
	var in propCloseIn
	if r.ContentLength != 0 && !readJSON(w, r, &in) {
		return
	}
	if in.Spam && (c.actor.Kind == "agent" || !a.can(r.Context(), c, authz.ProjectSettings, p)) {
		a.deny(w, r, c, authz.ProjectSettings, "proposal", strconv.Itoa(pr.Number))
		return
	}
	u, err := a.d.Q.GetUser(r.Context(), c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	if in.Spam {
		err = a.prop.Props.CloseAsSpam(r.Context(), p, u, pr.Number, "")
	} else {
		err = a.prop.Props.Close(r.Context(), p, u, pr.Number, reason, "")
	}
	if err != nil {
		a.failProp(w, err)
		return
	}
	out, good := a.releida(w, r, p, pr.Number, "La propuesta se cerró")
	if !good {
		return
	}
	ok(w, a.propView(a.projectBase(org.Slug, p.Slug), out))
}

func (a *API) propMerge(w http.ResponseWriter, r *http.Request, c caller) {
	_, pr, good := a.propFor(w, r, c)
	if !good {
		return
	}
	org, p, _, _ := a.projectFor(w, r, c)
	if !a.can(r.Context(), c, authz.ProjectLand, p) {
		a.deny(w, r, c, authz.ProjectLand, "proposal", strconv.Itoa(pr.Number))
		return
	}
	var in mergeIn
	if !decodeBody(w, r, &in) {
		return
	}
	if c, p, good = a.stillMay(w, r, c, p, authz.ProjectLand); !good { // recibir el cuerpo puede tardar
		return
	}
	if !a.canEnter(w, r, c, p) {
		return
	}
	if in.Version <= 0 {
		failDetails(w, http.StatusUnprocessableEntity, "version_required", "Di en `version` qué versión de la propuesta revisaste.", versionRequired)
		return
	}
	u, err := a.d.Q.GetUser(r.Context(), c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	base := a.projectBase(org.Slug, p.Slug)
	fixes, err := a.mergeFixes(r.Context(), c, p, pr, u)
	if err != nil {
		a.failProp(w, err)
		return
	}
	confirmed, note := confirmFixes(fixes, in.CloseFixes)
	res, err := a.prop.Props.MergeSeen(proposals.WithOverride(audit.WithIP(r.Context(), c.ip), in.OverrideReason), p, base, u, pr.Number, in.Version, in.Title, confirmed...)
	if err != nil {
		a.failProp(w, err)
		return
	}
	out, good := a.releida(w, r, p, pr.Number, mergeDone(res.Pending, res.Tx))
	if !good {
		return
	}
	j := a.propView(base, out)
	done := mergeOut{Proposal: j, Tx: res.Tx, PendingApproval: res.Pending, Fixes: fixes, FixesNote: note, Warnings: res.Warnings}
	if res.Pending {
		done.Zones, done.Next = a.heldMergeNext(r.Context(), c, p, res.Detail)
	}
	ok(w, done)
}

// confirmFixes deja en `closes` solo lo que quien une pidió por su nombre: el texto puede haber cambiado desde que lo leyó. Devuelve
// lo que se cierra y, si algo se queda sin cerrar, el porqué.
func confirmFixes(fixes []mergeFix, asked []string) ([]issues.Confirmado, string) {
	want := map[string]bool{}
	for _, x := range asked {
		if x = strings.TrimSpace(x); !strings.Contains(x, "#") {
			x = "#" + x
		}
		want[x] = true
	}
	var out []issues.Confirmado
	var unasked []string // lo que el texto pedía cerrar
	for i, f := range fixes {
		ref := f.Project + "#" + strconv.Itoa(f.Number)
		if f.Closes {
			unasked = append(unasked, ref)
		}
		if fixes[i].Closes = f.Closes && want[ref]; fixes[i].Closes {
			out = append(out, issues.Confirmado{Project: f.project, Number: f.Number})
			delete(want, ref)
		}
	}
	switch {
	case len(asked) == 0 && len(unasked) > 0:
		nums := make([]string, len(unasked))
		for i, ref := range unasked {
			nums[i] = strings.TrimPrefix(ref, "#")
		}
		return out, "No se cierra " + strings.Join(unasked, ", ") + ": al unir solo se cierra lo que confirmas en `close_fixes` (con jh, `--cierra " +
			strings.Join(nums, ",") + "`). Si ya quedó hecho, ciérralo (`jh issue cerrar`)."
	case len(asked) == 0 && len(fixes) > 0:
		return out, "No se cierra ningún issue: no puedes cerrar los que pide el texto."
	case len(want) > 0:
		return out, "No se cierran " + strings.Join(slices.Sorted(maps.Keys(want)), ", ") + ": el título y la descripción no los piden o no puedes cerrarlos."
	}
	return out, ""
}

// mergeFixes son los `fixes` del título y la descripción y cuáles puede cerrar u al unir: vale su permiso (y el alcance de su token).
func (a *API) mergeFixes(ctx context.Context, c caller, p store.Project, pr proposals.Proposal, u store.User) ([]mergeFix, error) {
	out := []mergeFix{}
	if a.iss.Issues == nil {
		return out, nil
	}
	cp := a.prop.Props.Project(ctx, p)
	text, err := a.prop.Props.MergeText(ctx, p, pr)
	if err != nil {
		return nil, err
	}
	list, err := a.iss.Issues.Cierres(ctx, cp, u, text)
	if err != nil {
		return nil, err
	}
	for _, x := range list {
		may := x.May && a.can(ctx, c, authz.ProjectLand, p)
		if x.ProjectID != p.ID {
			row, err := a.d.Q.ProjectByID(ctx, x.ProjectID)
			if err != nil {
				return nil, err
			}
			target := row // la fila entera: authz necesita saber si está en duda
			if !a.can(ctx, c, authz.ProjectRead, target) {
				continue // el token no llega a ese proyecto: ni se nombra
			}
			may = may && a.can(ctx, c, authz.ProjectLand, target)
		}
		out = append(out, mergeFix{Number: x.Number, Project: x.Project, Title: x.Title, HiddenText: hiddenLines(x.Title), Closes: may, project: x.ProjectID})
	}
	return out, nil
}

// propReady marca una propuesta lista para revisión (ready) o la devuelve a borrador (!ready): la autora o quien puede hacer land.
func (a *API) propReady(ready bool) func(http.ResponseWriter, *http.Request, caller) {
	return func(w http.ResponseWriter, r *http.Request, c caller) {
		_, pr, good := a.propFor(w, r, c)
		if !good {
			return
		}
		org, p, _, _ := a.projectFor(w, r, c)
		if !a.can(r.Context(), c, authz.ProjectPropose, p) || !a.canTouch(r, c, pr, p) {
			a.denyTouch(w, r, c, authz.ProjectPropose, p, pr.Number)
			return
		}
		if !a.gateBlocked(w, r, c, p) {
			return
		}
		u, err := a.d.Q.GetUser(r.Context(), c.actor.ID)
		if err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
			return
		}
		if ready {
			err = a.prop.Props.MarkReady(r.Context(), p, u, pr.Number)
		} else {
			err = a.prop.Props.MarkDraft(r.Context(), p, u, pr.Number)
		}
		if err != nil {
			a.failProp(w, err)
			return
		}
		out, good := a.releida(w, r, p, pr.Number, "El cambio de borrador se guardó")
		if !good {
			return
		}
		ok(w, a.propView(a.projectBase(org.Slug, p.Slug), out))
	}
}
