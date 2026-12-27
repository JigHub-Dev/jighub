package api

// `POST /api/v1/projects/{org}/{project}/commits`: varios archivos (crear, cambiar, borrar) como un solo cambio de jig, para bots,
// CMS y scripts que no clonan (docs/diseno/ESCRIBIR-POR-API.md). La escritura es la de internal/escritura, con las reglas de la
// web; aquí se decide quién puede, por cuál camino va (tronco o propuesta) y qué se contesta.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/averia"
	"jighub/internal/community"
	"jighub/internal/escritura"
	"jighub/internal/idempotencia"
	"jighub/internal/obs"
	"jighub/internal/proposals"
	"jighub/internal/quota"
	"jighub/internal/reglaclaves"
	"jighub/internal/store"
	"jighub/internal/tope"
	"jighub/internal/trunks"
)

const (
	// Envíos por cuenta (una persona y sus agentes gastan juntos): los guardados que admite el editor web.
	commitMax    = 30
	commitWindow = 10 * time.Minute

	maxIdempotencyKey = 200
	commitListed      = 50 // rutas que se anotan en la auditoría
)

func (a *API) registerCommits() {
	if a.commitLim == nil {
		a.commitLim = newLimiter(commitWindow)
	}
	a.handle("POST "+projectGroup+"/commits", a.need(a.commitCreate))
	a.handle("POST "+projectGroup+"/restore", a.need(a.restoreFile)) // restaurar.go
	a.handle("POST "+projectGroup+"/move", a.need(a.movePaths))      // mover.go
}

// ---- formas ----

type commitFileIn struct {
	Path          string  `json:"path"`
	Content       *string `json:"content,omitempty"`
	ContentBase64 *string `json:"content_base64,omitempty"`
	Delete        bool    `json:"delete,omitempty"`
	Executable    bool    `json:"executable,omitempty"`
	// Edits cambia trozos del archivo en vez de mandarlo entero (editar.go).
	Edits []commitEdit `json:"edits,omitempty"`
}

// commitFiles corta mientras decodifica: 12 MiB de `[{},{},…]` son millones de elementos.
type commitFiles []commitFileIn

var errTooManyCommitFiles = errors.New("Un envío admite hasta " + strconv.Itoa(escritura.MaxFiles) + " archivos: repártelo en varios.")

func (l *commitFiles) UnmarshalJSON(b []byte) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	tok, err := dec.Token()
	if err != nil || tok == nil { // null
		return err
	}
	if tok != json.Delim('[') {
		return shapeError{"files", "una lista"}
	}
	*l = (*l)[:0]
	for dec.More() {
		if len(*l) >= escritura.MaxFiles {
			return errTooManyCommitFiles
		}
		var f commitFileIn
		if err := dec.Decode(&f); err != nil {
			return err
		}
		*l = append(*l, f)
	}
	return nil
}

type commitIn struct {
	BaseTx       uint64      `json:"base_tx"`
	Motive       string      `json:"motive"`
	Notes        string      `json:"notes,omitempty"`
	Files        commitFiles `json:"files"`
	AllowSecrets []string    `json:"allow_secrets,omitempty"`
	// AllowMassDelete confirma un borrado que jig frena por grande (409 `mass_delete`).
	AllowMassDelete bool `json:"allow_mass_delete,omitempty"`
	// Replace son las rutas donde se confirma reemplazar casi todo lo que había (409 `likely_clobber`).
	Replace []string `json:"replace,omitempty"`
	// Patch es un diff unificado, en vez de files (parche_aplicar.go).
	Patch string `json:"patch,omitempty"`
	// DryRun, con patch, solo dice qué cambiaría: no escribe.
	DryRun bool     `json:"dry_run,omitempty"`
	moved  []string // las rutas nuevas de `/move` (escritura.Request.Moved)
}

type commitOut struct {
	BaseTx uint64 `json:"base_tx"`
	Files  int    `json:"files"`
	// Tx es el cambio nuevo; no va si quedó como propuesta o una zona protegida lo retuvo.
	Tx              uint64 `json:"tx,omitempty"`
	URL             string `json:"url,omitempty"`
	PendingApproval bool   `json:"pending_approval"`
	Approval        string `json:"approval,omitempty"`
	// Proposal es la propuesta creada, cuando quien escribe no entra directo al tronco.
	Proposal int `json:"proposal,omitempty"`
	// AlreadyOpen va con proposal: ya estaba abierta con esto y no se abrió otra.
	AlreadyOpen  bool     `json:"already_open,omitempty"`
	CheckSkipped string   `json:"check_skipped,omitempty"`
	Warnings     []string `json:"warnings,omitempty"`
	// Zones y Next van con pending_approval: qué zonas lo retienen (solo a miembros), quién decide y qué hacer.
	Zones []string `json:"zones,omitempty"`
	Next  string   `json:"next,omitempty"`
	// Notes y Intents: lo que dejaron y avisaron sobre las rutas escritas (solo miembros). Texto de otros.
	Notes     []swarmNoteJSON  `json:"notes,omitempty"`
	MoreNotes int              `json:"more_notes,omitempty"`
	Intents   []pathIntentJSON `json:"intents,omitempty"`
	// TrunkRed: el tronco está en rojo, quién lo arregla y si lo escrito toca lo mismo (solo miembros).
	TrunkRed *trunkRedJSON `json:"trunk_red,omitempty"`
	// DryRun, Via, Preview y Clashes van con `dry_run`: por dónde entraría, qué cambiaría y qué chocaría.
	DryRun  bool            `json:"dry_run,omitempty"`
	Via     string          `json:"via,omitempty"`
	Preview []commitPreview `json:"preview,omitempty"`
	Clashes []propClash     `json:"conflicts,omitempty"`
}

// commitProblems es `error.details` de lo que no se escribió.
type commitProblems struct {
	BaseTx    uint64              `json:"base_tx"`
	Tip       uint64              `json:"tip,omitempty"`
	Problems  []escritura.Problem `json:"problems,omitempty"`
	Conflicts []propClash         `json:"conflicts,omitempty"`
	Paths     []string            `json:"paths,omitempty"`
	// Set es el campo que confirma lo frenado (409 `mass_delete`).
	Set map[string]any `json:"set,omitempty"`
}

// ---- ruta ----

// writesDirect dice si quien llama entra al tronco sin propuesta: su token y su cuenta pueden y el proyecto no exige revisión.
// Ante la duda, se propone (como en la web).
func (a *API) writesDirect(ctx context.Context, c caller, p store.Project) bool {
	if ctx.Value(proposeOnly{}) != nil || !a.can(ctx, c, authz.ProjectLand, p) {
		return false
	}
	need, err := accounts.ReviewRequired(ctx, a.d.Q, p.JigdProject)
	if err != nil {
		slog.ErrorContext(ctx, "reglas: no se pudo saber si el proyecto exige revisión", "proyecto", p.ID, "error", err)
		return false
	}
	return !need
}

func readCommit(w http.ResponseWriter, r *http.Request) (commitIn, [sha256.Size]byte, bool) {
	var in commitIn
	var sum [sha256.Size]byte
	h := sha256.New()
	pos := &posReader{r: io.TeeReader(r.Body, h)}
	dec := json.NewDecoder(pos)
	dec.DisallowUnknownFields()
	err := dec.Decode(&in)
	if err == nil {
		if _, more := dec.Token(); more != io.EOF {
			err = errExtraBody
		}
	}
	switch {
	case errors.Is(err, errTooManyCommitFiles):
		fail(w, http.StatusUnprocessableEntity, "too_many_files", err.Error())
		return in, sum, false
	case err != nil:
		badBody(w, r, &in, err, bodyRules{}, pos)
		return in, sum, false
	}
	h.Sum(sum[:0])
	return in, sum, true
}

// request pasa el cuerpo a lo que entiende la escritura. Cada archivo dice exactamente una cosa: su texto, su base64 o su borrado.
func (in commitIn) request(w http.ResponseWriter) (escritura.Request, bool) {
	req := escritura.Request{Base: in.BaseTx, Motive: in.Motive, Notes: in.Notes, AllowSecrets: in.AllowSecrets, AllowMassDelete: in.AllowMassDelete, Replace: in.Replace, Moved: in.moved, Changes: make([]escritura.Change, 0, len(in.Files))}
	for _, f := range in.Files {
		c := escritura.Change{Path: f.Path, Delete: f.Delete, Executable: f.Executable}
		switch {
		case f.Delete && (f.Content != nil || f.ContentBase64 != nil || f.Executable):
			fail(w, http.StatusUnprocessableEntity, "invalid", "Un borrado solo lleva path y delete: "+f.Path)
			return req, false
		case f.Delete:
		case (f.Content == nil) == (f.ContentBase64 == nil):
			fail(w, http.StatusUnprocessableEntity, "invalid", "Cada archivo lleva content o content_base64 (uno solo), delete o edits: "+f.Path)
			return req, false
		case f.Content != nil:
			c.Content = []byte(*f.Content)
		default:
			b, err := base64.StdEncoding.DecodeString(*f.ContentBase64)
			if err != nil {
				fail(w, http.StatusBadRequest, "invalid_request", "content_base64 de "+f.Path+" no es base64 válido.")
				return req, false
			}
			c.Content = b
		}
		req.Changes = append(req.Changes, c)
	}
	return req, true
}

func (a *API) commitCreate(w http.ResponseWriter, r *http.Request, c caller) {
	a.commit(w, r, c, false)
}

// commit escribe el envío del cuerpo. Con exact, cada archivo queda con el modo que dice (restaurar).
func (a *API) commit(w http.ResponseWriter, r *http.Request, c caller, exact bool) {
	org, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if t := r.URL.Query().Get("trunk"); t != "" && t != trunks.Principal {
		fail(w, http.StatusUnprocessableEntity, "invalid", "Por la API solo se escribe en principal: quita `trunk`. En otro tronco se trabaja con una carpeta de jig (jig start \"tarea\" --trunk <tronco>).")
		return
	}
	direct := a.writesDirect(r.Context(), c, p)
	act := authz.ProjectLand
	if direct {
		if !a.gateBlocked(w, r, c, p) || !a.canEnter(w, r, c, p) {
			return
		}
	} else {
		act = authz.ProjectPropose
		if !a.can(r.Context(), c, act, p) {
			a.deny(w, r, c, act, "project", p.ID.String())
			return
		}
		if a.prop.Props != nil { // antes de leer el cuerpo: la propuesta no se podría abrir
			if err := a.prop.Props.TakesNew(r.Context(), p); err != nil {
				a.failProp(w, err)
				return
			}
		}
		if r, good = a.gateWrite(w, r, c, p, community.ActPropose); !good {
			return
		}
	}
	if authz.DiskFull() && !direct { // una propuesta se guarda en jighub
		fail(w, http.StatusServiceUnavailable, "disk_full", authz.DiskFullMessage)
		return
	}
	if a.t.JD == nil || (!direct && a.prop.Props == nil) {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta instalación no puede escribir archivos por la API ahora mismo.")
		return
	}
	key := r.Header.Get("Idempotency-Key")
	if len(key) > maxIdempotencyKey {
		fail(w, http.StatusBadRequest, "invalid_request", "Idempotency-Key admite hasta "+strconv.Itoa(maxIdempotencyKey)+" caracteres.")
		return
	}
	done, good := uploading(w, c)
	if !good {
		return
	}
	defer done()
	if _, reset, allowed := a.commitLim.take(c.payer.String(), commitMax); !allowed {
		obs.CountRateLimited(obs.LimiterAPI)
		failCap(w, http.StatusTooManyRequests, "rate_limited", "Pasaste los "+strconv.Itoa(commitMax)+" envíos de archivos cada 10 minutos. Espera "+tope.Wait(time.Until(reset))+".",
			capDetails{Resource: "file_commits", Limit: commitMax, Used: commitMax, Window: waitSeconds(commitWindow), RetryAfter: waitSeconds(time.Until(reset))})
		return
	}
	u, err := a.d.Q.GetUser(r.Context(), c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	var counted proposals.Input // antes de leer el cuerpo: la petición cuenta aunque luego no sirva
	if !direct {
		if err := a.prop.Props.Admit(r.Context(), p, u, &counted); err != nil {
			a.failProp(w, err)
			return
		}
	}
	r, release, good := a.reserveBody(w, r)
	if !good {
		return
	}
	defer release()
	in, sum, good := readCommit(w, r)
	if !good {
		return
	}
	// Recibir el cuerpo puede tardar: se vuelve a mirar quién es, qué puede y cómo está el proyecto.
	if c, p, good = a.stillMay(w, r, c, p, act); !good {
		return
	}
	r = c.signed(r)
	ctx := r.Context()
	if direct && !a.writesDirect(ctx, c, p) {
		fail(w, http.StatusForbidden, "review_required", "Ya no puedes escribir directo en el tronco. No se escribió nada: repite el envío y quedará como propuesta.")
		return
	}
	id, kept := "", false
	var claim uuid.UUID
	if key != "" && !in.DryRun {
		h := sha256.Sum256([]byte(u.ID.String() + "\x00" + p.ID.String() + "\x00" + key))
		id = hex.EncodeToString(h[:])
		var prior *idempotencia.Prior
		var err error
		claim, prior, err = a.idem.Begin(ctx, idempotencia.Commits, id, c.payer, []byte{}, sum[:], idemLease(ctx))
		if err != nil {
			idemFailed(w, r, err, idempotencia.Commits.Entries)
			return
		}
		if prior != nil {
			var out commitOut
			switch {
			case !bytes.Equal(prior.Body, sum[:]):
				fail(w, http.StatusUnprocessableEntity, "idempotency_key_reused", "Esa Idempotency-Key ya se usó con otro cuerpo. No se escribió nada.")
			case !prior.Done:
				w.Header().Set("Retry-After", "5")
				fail(w, http.StatusConflict, "request_in_progress", idemRunningText)
			case prior.Lost || json.Unmarshal(prior.Response, &out) != nil:
				fail(w, http.StatusConflict, "idempotency_response_not_saved", idemLostText)
			default:
				w.Header().Set("Idempotency-Replayed", "true")
				a.writeNotices(ctx, c, cp, p, in.Files, &out) // no se recuerdan: se miran de nuevo
				writeCommit(w, prior.Status, out)
			}
			return
		}
		defer func() {
			if !kept {
				a.idemRelease(ctx, id, claim)
			}
		}()
		if direct {
			averia.KeyProtects(w) // jig reconoce el envío repetido por su `id`, también tras un 5xx
		}
	}
	svc := escritura.Service{JD: a.t.JD, Q: a.d.Q, Space: a.t.Space, Props: a.prop.Props}
	var req escritura.Request
	var preview []commitPreview
	switch {
	case in.Patch != "":
		if req, preview, good = a.patchRequest(w, r, c, p, svc, &in, direct); !good {
			return
		}
	case in.DryRun:
		fail(w, http.StatusUnprocessableEntity, "invalid", "Por aquí, dry_run va solo con patch.")
		return
	default:
		if !a.expandEdits(w, ctx, p, &in, direct) {
			return
		}
		if req, good = in.request(w); !good {
			return
		}
	}
	if in.DryRun && strings.TrimSpace(req.Motive) == "" {
		req.Motive = "ensayo" // un ensayo no queda en la historia
	}
	for i := range req.Changes {
		req.Changes[i].ExactMode = exact
	}
	// Con el disco casi lleno entra solo lo que borra: liberar nunca se frena.
	if !in.DryRun && authz.DiskFull() && slices.ContainsFunc(req.Changes, func(c escritura.Change) bool { return !c.Delete }) {
		fail(w, http.StatusServiceUnavailable, "disk_full", authz.DiskFullMessage)
		return
	}
	limits, err := a.t.JD.LandLimits(ctx)
	if err != nil {
		a.failJD(w, err)
		return
	}
	req.Rule = reglaclaves.For(ctx, a.t.JD, p.JigdProject).Since(escritura.Before(ctx, a.t.JD, p.JigdProject, req.Base))
	if err := req.Check(escritura.LimitsFor(limits, direct)); err != nil {
		a.failCommit(w, r, c, p, in.BaseTx, direct, err)
		return
	}
	if in.DryRun {
		a.patchPreview(w, r, c, p, svc, req, preview, direct)
		return
	}
	var res escritura.Result
	if direct {
		req.Lang = a.LanguageOf(ctx, c.actor.ID, r.Header.Get("Accept-Language"))
		res, err = svc.Land(ctx, p, u, req, id)
	} else {
		res, err = svc.Propose(ctx, p, u, req, counted)
	}
	if err != nil {
		a.failCommit(w, r, c, p, in.BaseTx, direct, err)
		return
	}
	out := commitOut{BaseTx: req.Base, Files: len(req.Changes), Tx: res.Tx, PendingApproval: res.Pending, Approval: res.Approval,
		Proposal: res.Proposal, AlreadyOpen: res.AlreadyOpen, CheckSkipped: res.CheckSkipped, Warnings: res.Warnings}
	paths := make([]string, 0, min(len(req.Changes), commitListed))
	deleted := 0
	for _, ch := range req.Changes {
		if ch.Delete {
			deleted++
		}
		if len(paths) < commitListed {
			paths = append(paths, ch.Path)
		}
	}
	detail := map[string]any{"origen": "api", "proyecto": p.Slug, "base": req.Base, "files": len(req.Changes), "deleted": deleted, "paths": paths, "via": "land"}
	status := http.StatusCreated
	switch {
	case res.Proposal != 0:
		detail["via"], detail["proposal"] = "proposal", res.Proposal
		out.URL = a.base(org, p) + "/propuestas/" + strconv.Itoa(res.Proposal)
	case res.Pending:
		detail["pending"], detail["approval"] = true, res.Approval
		out.Zones, out.Next = a.heldNext(ctx, c, p, "", res.Approval)
		out.URL = a.base(org, p) + "/aprobaciones"
		status = http.StatusAccepted
	default:
		detail["tx"] = res.Tx
		out.URL = a.base(org, p) + "/cambio/" + strconv.FormatUint(res.Tx, 10)
	}
	if id != "" {
		kept = true
		raw, err := json.Marshal(out)
		if err != nil {
			slog.ErrorContext(ctx, "no se pudo guardar la respuesta de una Idempotency-Key", "error", err)
		} else {
			a.idemKeep(ctx, idempotencia.Commits, id, claim, status, nil, raw, sum[:])
		}
	}
	a.au.Log(context.WithoutCancel(ctx), audit.Event{OrgID: &org.ID, Action: "code.commit", ResourceKind: "project", ResourceID: p.ID.String(), Detail: detail, IP: c.ip}.By(c.actor))
	if res.Tx != 0 && a.t.OnCommit != nil {
		a.t.OnCommit(p, res.Tx)
	}
	a.writeNotices(ctx, c, cp, p, in.Files, &out)
	writeCommit(w, status, out)
}

func writeCommit(w http.ResponseWriter, status int, out commitOut) {
	saidAll(w, out.Warnings)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(out)
}

// failCommit contesta por qué no se escribió nada. direct: iba al tronco (si no, a una propuesta).
func (a *API) failCommit(w http.ResponseWriter, r *http.Request, c caller, p store.Project, base uint64, direct bool, err error) {
	var no *escritura.Refusal
	var full *quota.Exceeded
	var mem *tope.MemoryError
	switch {
	case errors.As(err, &no):
		d := commitProblems{BaseTx: base, Tip: no.Tip, Problems: no.Problems, Conflicts: clashesJSON(no.Conflicts), Paths: no.Paths}
		if no.Code == "mass_delete" {
			d.Set = map[string]any{"allow_mass_delete": true}
		}
		if no.Code == "likely_clobber" {
			d.Set = map[string]any{"replace": no.Paths}
		}
		failDetails(w, no.Status, no.Code, no.Msg, d)
	case errors.As(err, &full):
		if full.Installation {
			fail(w, http.StatusServiceUnavailable, "installation_full", "No se escribió nada: "+full.Error()+".")
			return
		}
		accounts.QuotaRejected(r.Context(), a.d.Q, accounts.AsQuotaError(full), audit.Event{ResourceKind: "project", ResourceID: p.ID.String(), IP: c.ip}.By(c.actor))
		failQuota(w, full, "No se escribió nada: "+full.Error()+".")
	case errors.As(err, &mem):
		a.failProp(w, err)
	case direct:
		a.failJD(w, err)
	default:
		a.failProp(w, err)
	}
}
