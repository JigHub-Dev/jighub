package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/conv"
	"jighub/internal/jigd"
	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

// API de Versiones, marcadores y troncos: /api/v1/projects/{org}/{project}/{releases,markers,trunks}. Leer = project.read (los
// proyectos públicos, sin cuenta); crear, publicar, editar y mover marcadores = project.land. Es la misma lógica que la web.

// ReleaseTools son los servicios de la API de versiones, marcadores y troncos; se conectan con SetReleases porque nacen después que
// la API. Las tres funciones son lo que la web ya sabe hacer con jigd y con el índice del tronco.
type ReleaseTools struct {
	Rels   *releases.Service
	Trunks *trunks.Service
	// Principal da el estado vivo del tronco principal (punta, verde, reversiones).
	Principal func(ctx context.Context, p store.Project) (trunks.PrincipalState, error)
	// Refresh pone al día el índice del tronco hasta la punta antes de resumir una versión.
	Refresh func(ctx context.Context, p store.Project, tip uint64) bool
	// Mtime es la fecha fija de los archivos de una versión (cuando entró su @N).
	Mtime func(ctx context.Context, p store.Project, tx uint64) time.Time
	// Slot toma un puesto de los de las subidas grandes, los mismos de la web (por cuenta, dirección y organización).
	Slot func(user, org uuid.UUID, ip string) (free func(), ok bool)
	// Body pone al cuerpo de una subida el ritmo mínimo y los plazos de las de la web.
	Body func(w http.ResponseWriter, body io.Reader) io.Reader
}

// SetReleases registra las rutas de versiones, marcadores y troncos.
func (a *API) SetReleases(t ReleaseTools) {
	a.rel = t
	b := "/api/v1/projects/{org}/{project}"
	a.handle("GET "+b+"/releases", a.any(a.relList))
	a.handle("POST "+b+"/releases", a.need(a.relCreate))
	a.handle("POST "+b+"/releases/generate-notes", a.need(a.relNotes))
	a.handle("GET "+b+"/release-note-settings", a.any(a.noteSettingsGet))
	a.handle("PUT "+b+"/release-note-settings", a.need(a.noteSettingsPut))
	a.handle("GET "+b+"/releases/latest", a.any(a.relLatest))
	a.handle("GET "+b+"/next-release", a.need(a.relNext)) // versiones_siguiente.go
	a.handle("GET "+b+"/releases/{tag}", a.any(a.relGet))
	a.handle("GET "+b+"/releases/{tag}/changes", a.any(a.relBrings)) // versiones_cambios.go
	a.handle("PATCH "+b+"/releases/{tag}", a.need(a.relPatch))
	a.handle("DELETE "+b+"/releases/{tag}", a.need(a.relDelete))
	a.handle("POST "+b+"/releases/{tag}/publish", a.need(a.relPublish))
	a.handle("GET "+b+"/releases/{tag}/readiness", a.need(a.relReadiness)) // versiones_antes.go
	a.handle("PUT "+b+"/releases/{tag}/withdrawn", a.need(a.relWithdraw))  // versiones_retirar.go
	a.handle("DELETE "+b+"/releases/{tag}/withdrawn", a.need(a.relRestore))
	a.handle("PUT "+b+"/releases/{tag}/schedule", a.need(a.relSchedule)) // versiones_programar.go
	a.handle("DELETE "+b+"/releases/{tag}/schedule", a.need(a.relUnschedule))
	a.handle(relRebuildRoute, a.need(a.relRebuild)) // versiones_rehacer.go
	a.handle("POST "+b+"/releases/{tag}/assets/{name}", a.need(a.assetUpload))
	a.handle("DELETE "+b+"/releases/{tag}/assets/{name}", a.need(a.assetDelete))
	a.handle("GET "+b+"/markers", a.any(a.markerList))
	a.handle("POST "+b+"/markers", a.need(a.markerCreate))
	a.handle("POST "+b+"/markers/{name}/move", a.need(a.markerMove))
	a.handle("DELETE "+b+"/markers/{name}", a.need(a.markerDelete))
	a.handle("GET "+b+"/markers/{name}/history", a.any(a.markerHistory)) // marcadores_historia.go
	a.handle("GET "+b+"/protected-markers", a.any(a.protectedGet))
	a.handle("PUT "+b+"/protected-markers", a.need(a.protectedPut))
	a.registerTrunkSettings()  // troncos_ajustes.go
	a.registerReleaseSocial(b) // versiones_social.go
	a.registerRoadmap()        // hoja_de_ruta.go
	a.registerOrgMilestones()  // hitos_org.go
	a.handle("GET "+b+"/trunks", a.any(a.trunkList))
	a.handle("GET "+b+"/trunks/{name}", a.any(a.trunkGet))              // troncos_detalle.go
	a.handle("GET "+b+"/changes/{tx}/releases", a.any(a.changeShipped)) // cambios_donde.go
	a.handle("POST "+b+"/trunks", a.need(a.trunkCreate))
	a.handle("POST "+b+"/trunks/{name}/close", a.need(a.trunkClose))
}

// ---------- versiones ----------

type assetJSON struct {
	Name        string    `json:"name"`
	Format      string    `json:"format"` // tar.gz | zip (generados) | upload (subido por alguien)
	State       string    `json:"state"`  // pending | ready | failed
	Size        int64     `json:"size"`
	SHA256      string    `json:"sha256,omitempty"`
	DownloadURL string    `json:"download_url"`
	SHA256URL   string    `json:"sha256_url"`
	BuiltAt     time.Time `json:"built_at,omitzero"`
	Error       string    `json:"error,omitempty"`
	Downloads   int64     `json:"downloads"` // descargas completas contadas por la web; no se guarda quién
	// Tx y Trunk son el @N de la versión a la que pertenece el archivo; UploadedBy, quién lo subió (vacío en los que genera
	// jighub). Cuándo está en built_at.
	Tx         uint64 `json:"tx"`
	Trunk      string `json:"trunk"`
	UploadedBy string `json:"uploaded_by,omitempty"`
}

type releaseJSON struct {
	Tag        string `json:"tag"`
	Title      string `json:"title"`
	HiddenText bool   `json:"hidden_text,omitempty"` // lleva algo que la web no enseña
	State      string `json:"state"`                 // draft | published
	Prerelease bool   `json:"prerelease"`
	Tx         uint64 `json:"tx"`
	Trunk      string `json:"trunk"`
	PrevTag    string `json:"prev_tag,omitempty"`
	PrevTx     uint64 `json:"prev_tx,omitempty"`
	// PrevTrunk es el tronco del @N de prev_tx; MarkedLatest, que alguien la fijó como «la última».
	PrevTrunk    string    `json:"prev_trunk,omitempty"`
	MarkedLatest bool      `json:"marked_latest,omitempty"`
	CreatedBy    string    `json:"created_by"`
	CreatedAt    time.Time `json:"created_at"`
	PublishedAt  time.Time `json:"published_at,omitzero"`
	URL          string    `json:"url"`
	// PublishAt es cuándo se publica solo un borrador; PublishError, por qué no salió a la hora.
	PublishAt    time.Time `json:"publish_at,omitzero"`
	PublishError string    `json:"publish_error,omitempty"`
	// PublishClosesMilestone: la publicación programada cerrará además el hito que se llama como la etiqueta.
	PublishClosesMilestone bool `json:"publish_closes_milestone,omitempty"`
	// WithdrawnAt es cuándo se retiró la versión y WithdrawnReason, por qué.
	WithdrawnAt     time.Time `json:"withdrawn_at,omitzero"`
	WithdrawnReason string    `json:"withdrawn_reason,omitempty"`
	Notes           *string   `json:"notes,omitempty"`
	// TextVersion, con las notas: la marca del título y las notas, para editar sin pisar a otro (`text_version` en PATCH).
	TextVersion string            `json:"text_version,omitempty"`
	Summary     *releases.Summary `json:"summary,omitempty"`
	Assets      []assetJSON       `json:"assets,omitempty"`
	Building    bool              `json:"building,omitempty"`
	// SHA256SumsURL baja las sumas de todos los archivos listos, para «sha256sum -c».
	SHA256SumsURL string `json:"sha256sums_url,omitempty"`
	// Discussion es la discusión de anuncio, para quien puede verla; Reactions, las cuentas. Solo al leer o editar una publicada.
	Discussion *releaseDiscussionJSON `json:"discussion,omitempty"`
	Reactions  []reactionCountJSON    `json:"reactions,omitempty"`
	// MilestoneClosed es el hito que se cerró al publicar con close_milestone; MilestoneError, por qué no se cerró.
	MilestoneClosed string `json:"milestone_closed,omitempty"`
	MilestoneError  string `json:"milestone_error,omitempty"`
}

func relState(rel releases.Release) string {
	if rel.Draft {
		return "draft"
	}
	return "published"
}

func (a *API) relView(base string, rel releases.Release) releaseJSON {
	j := releaseJSON{
		Tag: rel.Tag, Title: rel.Title, HiddenText: hiddenLines(rel.Title), State: relState(rel), Prerelease: rel.Prerelease, Tx: rel.Tx, Trunk: rel.Trunk, PrevTag: rel.PrevTag, PrevTx: rel.PrevTx,
		CreatedBy: rel.CreatedBy, CreatedAt: rel.CreatedAt, URL: base + "/versiones/" + rel.Tag,
	}
	if !rel.Draft {
		j.PublishedAt = rel.Published
	}
	if rel.PrevTag != "" {
		j.PrevTrunk = rel.PrevTrunk
	}
	j.MarkedLatest = rel.MarkedLatest
	j.PublishAt, j.PublishError = rel.PublishAt, rel.PublishError
	j.PublishClosesMilestone = rel.CloseMilestone
	j.WithdrawnAt, j.WithdrawnReason = rel.Withdrawn, rel.WithdrawnReason
	return j
}

// relDetail es relRead para quien acaba de escribir: lo escrito ya está, así que un fallo al leer los archivos solo se anota.
func (a *API) relDetail(ctx context.Context, base string, p store.Project, rel releases.Release) releaseJSON {
	j, _ := a.relRead(ctx, base, p, rel)
	return j
}

// relRead añade a la vista las notas, el resumen y los archivos. Con error, la lista de archivos está incompleta.
func (a *API) relRead(ctx context.Context, base string, p store.Project, rel releases.Release) (releaseJSON, error) {
	j := a.relView(base, rel)
	notes, sum := rel.NotesMD, rel.Summary
	j.Notes, j.Summary = &notes, &sum
	j.TextVersion = textVersion(rel.Title, notes)
	j.HiddenText = j.HiddenText || hiddenDocument(ctx, notes)
	assets, errAssets := a.rel.Rels.Assets(ctx, rel.ID)
	if !rel.Draft {
		a.rel.Rels.Resume(p, rel, assets, a.rel.Mtime(ctx, p, rel.Tx))
		j.Building = a.rel.Rels.Building(rel.ID)
	}
	for _, as := range assets {
		d := base + "/versiones/" + url.PathEscape(rel.Tag) + "/descargar/" + url.PathEscape(as.Name)
		j.Assets = append(j.Assets, assetJSON{Name: as.Name, Format: as.Format, State: as.State, Size: as.Size, SHA256: as.SHA256, DownloadURL: d, SHA256URL: d + ".sha256", BuiltAt: as.BuiltAt, Error: as.Error, Downloads: as.Downloads, Tx: rel.Tx, Trunk: rel.Trunk})
	}
	atts, errAtts := a.rel.Rels.Attachments(ctx, rel.ID)
	for _, at := range atts {
		j.Assets = append(j.Assets, attachmentView(base, rel, at))
	}
	if slices.ContainsFunc(j.Assets, func(x assetJSON) bool { return x.State == "ready" }) {
		j.SHA256SumsURL = base + "/versiones/" + url.PathEscape(rel.Tag) + "/descargar/SHA256SUMS"
	}
	err := errors.Join(errAssets, errAtts)
	if err != nil {
		slog.WarnContext(ctx, "versiones: no se pudieron leer los archivos", "version", rel.Tag, "error", err)
	}
	return j, err
}

func (a *API) failRel(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, releases.ErrNotFound):
		fail(w, http.StatusNotFound, "not_found", "No existe esa versión.")
	case releases.IsForbidden(err):
		fail(w, http.StatusForbidden, "forbidden", err.Error())
	case releases.IsUserError(err):
		failField(w, http.StatusUnprocessableEntity, "invalid", err.Error(), err)
	default:
		fail(w, http.StatusBadGateway, "server_error", "No se pudo completar la operación.")
	}
}

// relOf lee la versión de la ruta. Un borrador solo lo ve quien puede hacer land: para el resto no existe.
func (a *API) relOf(w http.ResponseWriter, r *http.Request, c caller, p store.Project) (releases.Release, bool) {
	rel, err := a.rel.Rels.Get(r.Context(), p.ID, r.PathValue("tag"))
	if err != nil || (rel.Draft && !a.can(r.Context(), c, authz.ProjectLand, p)) {
		if err == nil || errors.Is(err, releases.ErrNotFound) {
			fail(w, http.StatusNotFound, "not_found", "No existe esa versión.")
		} else {
			a.failRel(w, err)
		}
		return rel, false
	}
	return rel, true
}

func (a *API) relList(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	limit, cursor, good := params(w, r)
	if !good {
		return
	}
	drafts := a.can(r.Context(), c, authz.ProjectLand, p)
	// El cursor es la etiqueta de la última de la página: desde ella sigue la consulta.
	var after *releases.Release
	if cursor != "" {
		rel, err := a.rel.Rels.Get(r.Context(), p.ID, cursor)
		if errors.Is(err, releases.ErrNotFound) || (err == nil && rel.Draft && !drafts) {
			fail(w, http.StatusBadRequest, "invalid_cursor", "La lista cambió desde que empezaste a leerla: pídela desde el principio.")
			return
		}
		if err != nil {
			a.failRel(w, err)
			return
		}
		after = &rel
	}
	rels, err := a.rel.Rels.HeadsAfter(r.Context(), p.ID, drafts, after, limit+1) // uno de más: dice si sigue
	if err != nil {
		a.failRel(w, err)
		return
	}
	base := a.base(org, p)
	pg := Page[releaseJSON]{Data: []releaseJSON{}}
	for i, rel := range rels {
		if i == limit {
			next := encodeCursor(pg.Data[i-1].Tag)
			pg.NextCursor = &next
			setNextLink(w, r, next)
			break
		}
		pg.Data = append(pg.Data, a.relView(base, rel))
	}
	ok(w, pg)
}

func (a *API) relLatest(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	rel, err := a.rel.Rels.Latest(r.Context(), p.ID)
	if err != nil {
		a.failRel(w, err)
		return
	}
	if rel == nil {
		fail(w, http.StatusNotFound, "not_found", "Este proyecto todavía no tiene versiones publicadas.")
		return
	}
	base := a.base(org, p)
	j, err := a.relRead(r.Context(), base, p, *rel)
	if err != nil {
		a.failRel(w, err)
		return
	}
	a.relSocial(r.Context(), c, p, cp, base, *rel, &j)
	ok(w, j)
}

func (a *API) relGet(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	rel, good := a.relOf(w, r, c, p)
	if !good {
		return
	}
	base := a.base(org, p)
	j, err := a.relRead(r.Context(), base, p, rel)
	if err != nil {
		a.failRel(w, err)
		return
	}
	a.relSocial(r.Context(), c, p, cp, base, rel, &j)
	ok(w, j)
}

// needLand responde 403 si el token no puede hacer land en el proyecto.
func (a *API) needLand(w http.ResponseWriter, r *http.Request, c caller, p store.Project, kind, id string) bool {
	if a.can(r.Context(), c, authz.ProjectLand, p) {
		return true
	}
	a.deny(w, r, c, authz.ProjectLand, kind, id)
	return false
}

// needTrunks es needLand más project.trunks: crear o cerrar un tronco no va incluido en entrar cambios.
func (a *API) needTrunks(w http.ResponseWriter, r *http.Request, c caller, p store.Project, kind, id string) bool {
	if !a.needLand(w, r, c, p, kind, id) {
		return false
	}
	if !a.can(r.Context(), c, authz.ProjectTrunks, p) {
		a.deny(w, r, c, authz.ProjectTrunks, kind, id)
		return false
	}
	return true
}

// stillMayTrunks vuelve a comprobar el permiso de siempre y project.trunks tras recibir el cuerpo.
func (a *API) stillMayTrunks(w http.ResponseWriter, r *http.Request, c caller, p store.Project, act authz.Action) (caller, store.Project, bool) {
	c, p, good := a.stillMay(w, r, c, p, act)
	if !good {
		return c, p, false
	}
	return a.stillMay(w, r, c, p, authz.ProjectTrunks)
}

// trunkActor es quien llama como actor de troncos y marcadores: una persona, o un agente que cuenta contra su responsable.
func (a *API) trunkActor(ctx context.Context, c caller) (trunks.Actor, error) {
	u, err := a.d.Q.GetUser(ctx, c.actor.ID)
	if err != nil {
		return trunks.Actor{}, err
	}
	act := trunks.Actor{Kind: "user", ID: &u.ID, Name: u.Handle, ResponsibleID: &u.ID}
	if u.Kind == "agent" {
		act.Kind, act.ResponsibleID = "agent", u.ResponsibleUserID
	}
	return act, nil
}

type relIn struct {
	Tag        string `json:"tag"`
	Title      string `json:"title,omitempty"`
	Notes      string `json:"notes,omitempty"`
	Tx         uint64 `json:"tx,omitempty"`     // @N del tronco; sin él, su punta
	Trunk      string `json:"trunk,omitempty"`  // el tronco de una versión del que sale; sin él, principal
	Latest     bool   `json:"latest,omitempty"` // fijarla como «la última»; pide publish
	Prerelease bool   `json:"prerelease,omitempty"`
	Publish    bool   `json:"publish,omitempty"`
}

func decodeBody(w http.ResponseWriter, r *http.Request, v any) bool {
	return readBody(w, r, v, bodyRules{max: 1 << 20})
}

// created contesta 201 con lo creado.
func created(w http.ResponseWriter, v any) {
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(v)
}

func (a *API) relCreate(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.projectFor(w, r, c)
	if !good || !a.needLand(w, r, c, p, "project", p.ID.String()) {
		return
	}
	var in relIn
	if !decodeBody(w, r, &in) {
		return
	}
	if c, p, good = a.stillMay(w, r, c, p, authz.ProjectLand); !good { // recibir el cuerpo puede tardar
		return
	}
	ctx := r.Context()
	who, err := a.trunkActor(ctx, c)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	ps, err := a.rel.Principal(ctx, p)
	if err != nil {
		a.failJD(w, err)
		return
	}
	a.rel.Refresh(ctx, p, ps.Tip)
	// Un borrador sin notas las trae escritas. Al publicar de una vez no: nadie las habría visto antes de salir.
	if !in.Publish && strings.TrimSpace(in.Notes) == "" {
		n, err := a.rel.Rels.GenerateNotes(ctx, p, releases.NotesRequest{Tx: in.Tx, Trunk: in.Trunk, Tip: ps.Tip, Link: a.base(org, p)})
		switch {
		case err == nil:
			in.Notes = n.Markdown
		case !releases.IsUserError(err): // el @N que no existe lo dice Create
			slog.ErrorContext(ctx, "api: notas de una versión nueva", "error", err)
		}
	}
	rel, err := a.rel.Rels.Create(ctx, p, cp, who, ps.Tip, releases.Input{Tag: in.Tag, Title: in.Title, Notes: in.Notes, Tx: in.Tx, Trunk: in.Trunk, Prerelease: in.Prerelease, Publish: in.Publish, Latest: in.Latest})
	if err != nil {
		a.failRel(w, err)
		return
	}
	a.relAudit(ctx, c, p, "release.create", rel.Tag)
	if in.Publish {
		a.relAudit(ctx, c, p, "release.publish", rel.Tag)
		_ = a.rel.Rels.StartBuild(p, rel, a.rel.Mtime(ctx, p, rel.Tx))
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(a.relDetail(ctx, a.base(org, p), p, rel))
}

func (a *API) relPublish(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.projectFor(w, r, c)
	if !good || !a.needLand(w, r, c, p, "release", r.PathValue("tag")) || !a.gateBlocked(w, r, c, p) {
		return
	}
	// Con `imported=true` publicar no avisa a nadie: lo pide quien además configura los webhooks.
	origin, good := a.relOrigin(w, r, c, p)
	if !good {
		return
	}
	ctx := r.Context()
	who, err := a.trunkActor(ctx, c)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	if ps, err := a.rel.Principal(ctx, p); err == nil {
		a.rel.Refresh(ctx, p, ps.Tip)
	}
	var rel releases.Release
	if origin != nil {
		rel, err = a.rel.Rels.PublishImported(ctx, p, cp, who, r.PathValue("tag"), *origin)
	} else {
		rel, err = a.rel.Rels.Publish(ctx, p, cp, who, r.PathValue("tag"))
	}
	if err != nil {
		a.failRel(w, err)
		return
	}
	a.relAudit(ctx, c, p, "release.publish", rel.Tag)
	_ = a.rel.Rels.StartBuild(p, rel, a.rel.Mtime(ctx, p, rel.Tx))
	j := a.relDetail(ctx, a.base(org, p), p, rel)
	a.closeMilestoneOnPublish(r, c, p, cp, rel, &j)
	ok(w, j)
}

// relOrigin lee de la dirección lo que una versión traía de otra instalación; nil si no es una importada.
func (a *API) relOrigin(w http.ResponseWriter, r *http.Request, c caller, p store.Project) (*releases.Origin, bool) {
	q := r.URL.Query()
	if q.Get("imported") != "true" {
		return nil, true
	}
	if !a.can(r.Context(), c, authz.ProjectSettings, p) {
		a.deny(w, r, c, authz.ProjectSettings, "release", r.PathValue("tag"))
		return nil, false
	}
	o := &releases.Origin{Latest: q.Get("latest") == "true", Withdrawn: q.Get("withdrawn_reason")}
	for name, to := range map[string]*time.Time{"created_at": &o.CreatedAt, "published_at": &o.PublishedAt} {
		v := q.Get(name)
		if v == "" {
			continue
		}
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			failDetails(w, http.StatusUnprocessableEntity, "invalid", "`"+name+"` es una fecha en RFC 3339.",
				campoerr.Dato{Field: name, Expected: "una fecha en RFC 3339"})
			return nil, false
		}
		*to = t
	}
	return o, true
}

type relNotesIn struct {
	Tag         string `json:"tag,omitempty"`          // una versión que ya existe: hasta su @N
	Tx          uint64 `json:"tx,omitempty"`           // o hasta este @N (sin ninguno, la punta)
	PreviousTag string `json:"previous_tag,omitempty"` // vacío: la publicada anterior
	Trunk       string `json:"trunk,omitempty"`        // el tronco de `tx`; sin él, principal
}

type relNotesJSON struct {
	Notes       string `json:"notes"` // markdown; vacío si no entró nada
	PreviousTag string `json:"previous_tag,omitempty"`
	PreviousTx  uint64 `json:"previous_tx,omitempty"`
	Tx          uint64 `json:"tx"`
	Changes     int    `json:"changes"`
	Excluded    int    `json:"excluded,omitempty"` // de ellos, los que una etiqueta deja fuera
	Truncated   bool   `json:"truncated,omitempty"`
	// Trunk es el tronco de `tx` y PreviousTrunk el de `previous_tx`.
	Trunk         string `json:"trunk,omitempty"`
	PreviousTrunk string `json:"previous_trunk,omitempty"`
}

// relNotes genera un borrador de notas. No guarda nada: quien llama lo pone, si quiere, al crear o editar la versión.
func (a *API) relNotes(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good || !a.needLand(w, r, c, p, "project", p.ID.String()) {
		return
	}
	var in relNotesIn
	if !decodeBody(w, r, &in) {
		return
	}
	if c, p, good = a.stillMay(w, r, c, p, authz.ProjectLand); !good {
		return
	}
	ctx := r.Context()
	if in.Tag != "" {
		if in.Tx != 0 || in.Trunk != "" {
			failDetails(w, http.StatusUnprocessableEntity, "invalid", "Manda `tag` o `tx` (con su `trunk`), no los dos.",
				campoerr.Dato{Field: "tag", Expected: "tag o tx, uno de los dos"})
			return
		}
		rel, err := a.rel.Rels.Get(ctx, p.ID, in.Tag)
		if err != nil {
			a.failRel(w, err)
			return
		}
		in.Tx, in.Trunk = rel.Tx, rel.Trunk
	}
	ps, err := a.rel.Principal(ctx, p)
	if err != nil {
		a.failJD(w, err)
		return
	}
	a.rel.Refresh(ctx, p, ps.Tip)
	n, err := a.rel.Rels.GenerateNotes(ctx, p, releases.NotesRequest{Tx: in.Tx, Trunk: in.Trunk, Tip: ps.Tip, Since: in.PreviousTag, Link: a.base(org, p)})
	if err != nil {
		a.failRel(w, err)
		return
	}
	ok(w, relNotesJSON{Notes: n.Markdown, PreviousTag: n.PrevTag, PreviousTx: n.PrevTx, Tx: n.Tx, Changes: n.Changes, Excluded: n.Excluded, Truncated: n.Truncated,
		Trunk: n.Trunk, PreviousTrunk: n.PrevTrunk})
}

// ---------- ajustes de las notas ----------

type relNoteSettingsIn struct {
	Sections []releases.NoteSection `json:"sections"`
	Exclude  []string               `json:"exclude"`
}

type relNoteSettingsJSON struct {
	Sections []releases.NoteSection `json:"sections"`
	Exclude  []string               `json:"exclude"`
	Default  bool                   `json:"default"` // las secciones son las de omisión
}

func noteSettingsView(r releases.NoteRules, custom bool) relNoteSettingsJSON {
	return relNoteSettingsJSON{Sections: r.Sections, Exclude: r.Exclude, Default: !custom}
}

func (a *API) noteSettingsGet(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	rules, custom, err := a.rel.Rels.NoteRules(r.Context(), p.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los ajustes.")
		return
	}
	ok(w, noteSettingsView(rules, custom))
}

func (a *API) noteSettingsPut(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectSettings, p) {
		a.deny(w, r, c, authz.ProjectSettings, "project", p.ID.String())
		return
	}
	var in relNoteSettingsIn
	if !decodeBody(w, r, &in) {
		return
	}
	if c, p, good = a.stillMay(w, r, c, p, authz.ProjectSettings); !good { // recibir el cuerpo puede tardar
		return
	}
	if in.Sections == nil || in.Exclude == nil { // un cuerpo a medias no borra la otra mitad
		failDetails(w, http.StatusUnprocessableEntity, "invalid", "Faltan `sections` o `exclude`; las dos listas vacías dejan los ajustes como al principio.",
			campoerr.Dato{Field: "sections", Expected: "sections y exclude, dos listas"})
		return
	}
	if _, err := a.rel.Rels.SaveNoteRules(r.Context(), p, c.actor, releases.NoteRules{Sections: in.Sections, Exclude: in.Exclude}); err != nil {
		if !releases.IsUserError(err) {
			fail(w, http.StatusInternalServerError, "server_error", "No se guardaron los ajustes.")
			return
		}
		a.failRel(w, err)
		return
	}
	a.noteSettingsGet(w, r, c)
}

type relPatchIn struct {
	Title      *string `json:"title,omitempty"`
	Notes      *string `json:"notes,omitempty"`
	Prerelease *bool   `json:"prerelease,omitempty"`
	Latest     *bool   `json:"latest,omitempty"` // fijarla como «la última», o dejar de fijarla
	// TextVersion es opcional: la del detalle. Con ella, title y notes solo se escriben si siguen siendo esos.
	TextVersion *string `json:"text_version,omitempty"`
}

func (a *API) relPatch(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.projectFor(w, r, c)
	if !good || !a.needLand(w, r, c, p, "release", r.PathValue("tag")) {
		return
	}
	var in relPatchIn
	if !decodeBody(w, r, &in) {
		return
	}
	if c, p, good = a.stillMay(w, r, c, p, authz.ProjectLand); !good { // recibir el cuerpo puede tardar
		return
	}
	ctx := r.Context()
	who, err := a.trunkActor(ctx, c)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	if in.TextVersion != nil && (in.Title != nil || in.Notes != nil) {
		cur, err := a.rel.Rels.Get(ctx, p.ID, r.PathValue("tag"))
		if err != nil {
			a.failRel(w, err)
			return
		}
		if textVersion(cur.Title, cur.NotesMD) != *in.TextVersion {
			failTextChanged(w)
			return
		}
		ctx = releases.WithSeen(ctx, cur.Title, cur.NotesMD) // y otra vez al escribir
	}
	var out releases.Release
	edits := in.Title != nil || in.Notes != nil || in.Prerelease != nil
	if edits && in.Latest != nil { // si la marca no va a entrar, tampoco se guarda lo demás
		err = a.rel.Rels.CheckLatest(ctx, p, r.PathValue("tag"), *in.Latest, in.Prerelease)
	}
	if err == nil && (in.Latest == nil || edits) {
		out, err = a.rel.Rels.Update(ctx, p, who, r.PathValue("tag"), in.Title, in.Notes, in.Prerelease)
	}
	if err == nil && in.Latest != nil {
		out, err = a.rel.Rels.SetLatest(ctx, p, who, r.PathValue("tag"), *in.Latest)
	}
	if errors.Is(err, conv.ErrStale) {
		failTextChanged(w)
		return
	}
	if err != nil {
		a.failRel(w, err)
		return
	}
	a.relAudit(ctx, c, p, "release.edit", out.Tag)
	base := a.base(org, p)
	j := a.relDetail(ctx, base, p, out)
	a.relSocial(ctx, c, p, cp, base, out, &j)
	ok(w, j)
}

func (a *API) relDelete(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good || !a.needLand(w, r, c, p, "release", r.PathValue("tag")) || !a.gateBlocked(w, r, c, p) {
		return
	}
	who, err := a.trunkActor(r.Context(), c)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	if err := a.rel.Rels.DeleteDraft(r.Context(), p, who, r.PathValue("tag")); err != nil {
		if releases.IsUserError(err) && !releases.IsForbidden(err) {
			failConflict(w, "conflict", err)
			return
		}
		a.failRel(w, err)
		return
	}
	a.relAudit(r.Context(), c, p, "release.delete_draft", r.PathValue("tag"))
	w.WriteHeader(http.StatusNoContent)
}

// ---------- marcadores ----------

type markerJSON struct {
	Name       string    `json:"name"`
	Kind       string    `json:"kind"` // server (los pone jig: @verde, @verde-completo) | fixed | moving
	Tx         uint64    `json:"tx"`
	Reason     string    `json:"reason,omitempty"`
	CreatedBy  string    `json:"created_by,omitempty"`
	CreatedAt  time.Time `json:"created_at,omitzero"`
	Protected  bool      `json:"protected,omitempty"`
	RevertedBy uint64    `json:"reverted_by,omitempty"`
	Warning    string    `json:"warning,omitempty"`
}

func markerView(m trunks.Marker) markerJSON {
	kind := m.Kind
	if kind == "auto" {
		kind = "server"
	}
	return markerJSON{Name: m.Name, Kind: kind, Tx: m.Tx, Reason: m.Reason, CreatedBy: m.By, CreatedAt: m.At, Protected: m.Protected, RevertedBy: m.Reverted, Warning: m.Warning}
}

// failTrunk traslada los errores de marcadores y troncos: los de jig (Conflict, Forbidden, NotFound) salen con su código HTTP y su texto.
func (a *API) failTrunk(w http.ResponseWriter, err error) {
	var te *trunks.Error
	switch {
	case errors.As(err, &te):
		switch te.Code {
		case "Conflict", "Closed":
			failField(w, http.StatusConflict, "conflict", te.Msg, err)
		case "TrunkLimit":
			if te.Resource == "" {
				fail(w, http.StatusTooManyRequests, "trunk_limit", te.Msg)
				return
			}
			failCap(w, http.StatusTooManyRequests, "trunk_limit", te.Msg,
				capDetails{Resource: te.Resource, Limit: int64(te.Limit), Used: int64(te.Used), How: "Cierra un tronco que ya no se use."})
		case "Forbidden":
			fail(w, http.StatusForbidden, "forbidden", te.Msg)
		case "NotFound":
			failField(w, http.StatusNotFound, "not_found", te.Msg, err)
		default:
			failField(w, http.StatusUnprocessableEntity, "invalid", te.Msg, err)
		}
	default:
		a.failJD(w, err)
	}
}

func (a *API) markers(ctx context.Context, p store.Project) ([]markerJSON, error) {
	var ps trunks.PrincipalState // las reversiones que se señalan son las de `principal`
	if jigd.TrunkOf(ctx) == "" {
		var err error
		if ps, err = a.rel.Principal(ctx, p); err != nil {
			return nil, err
		}
	}
	ms, err := a.rel.Trunks.Markers(ctx, p, ps)
	if err != nil {
		return nil, err
	}
	out := make([]markerJSON, 0, len(ms))
	for _, m := range ms {
		out = append(out, markerView(m))
	}
	return out, nil
}

// trunkCtx fija sobre qué tronco leen y escriben los marcadores: `?trunk=nombre` (sin él, `principal`).
func trunkCtx(r *http.Request) context.Context {
	return jigd.WithTrunk(r.Context(), strings.TrimSpace(r.URL.Query().Get("trunk")))
}

func (a *API) markerList(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	out, err := a.markers(trunkCtx(r), p)
	if err != nil {
		a.failTrunk(w, err)
		return
	}
	if pg, good := paginate(w, r, out, func(m markerJSON) string { return m.Name }, seqKey); good {
		ok(w, pg)
	}
}

// markerNow devuelve el marcador tal como quedó (o nil si ya no está).
func (a *API) markerNow(ctx context.Context, p store.Project, name string) *markerJSON {
	ms, err := a.markers(ctx, p)
	if err != nil {
		return nil
	}
	for i := range ms {
		if ms[i].Name == name {
			return &ms[i]
		}
	}
	return nil
}

type markerIn struct {
	Name   string `json:"name,omitempty"`
	Kind   string `json:"kind,omitempty"`
	Tx     uint64 `json:"tx"`
	Reason string `json:"reason"`
}

func (a *API) markerCreate(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good || !a.needLand(w, r, c, p, "project", p.ID.String()) {
		return
	}
	var in markerIn
	if !decodeBody(w, r, &in) {
		return
	}
	if c, p, good = a.stillMay(w, r, c, p, authz.ProjectLand); !good { // recibir el cuerpo puede tardar
		return
	}
	who, err := a.trunkActor(r.Context(), c)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	in.Name = strings.TrimPrefix(strings.TrimSpace(in.Name), "@")
	if err := a.rel.Trunks.CreateMarker(trunkCtx(r), p, who, in.Name, in.Kind, in.Tx, in.Reason); err != nil {
		a.failTrunk(w, err)
		return
	}
	w.WriteHeader(http.StatusCreated)
	if m := a.markerNow(trunkCtx(r), p, in.Name); m != nil {
		_ = json.NewEncoder(w).Encode(m)
		return
	}
	_ = json.NewEncoder(w).Encode(markerJSON{Name: in.Name, Kind: in.Kind, Tx: in.Tx, Reason: in.Reason, CreatedBy: who.Name})
}

func (a *API) markerMove(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good || !a.needLand(w, r, c, p, "marker", r.PathValue("name")) {
		return
	}
	var in markerIn
	if !decodeBody(w, r, &in) {
		return
	}
	if c, p, good = a.stillMay(w, r, c, p, authz.ProjectLand); !good { // recibir el cuerpo puede tardar
		return
	}
	who, err := a.trunkActor(r.Context(), c)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	name := strings.TrimPrefix(r.PathValue("name"), "@")
	if err := a.rel.Trunks.MoveMarker(trunkCtx(r), p, who, name, in.Tx, in.Reason); err != nil {
		a.failTrunk(w, err)
		return
	}
	if m := a.markerNow(trunkCtx(r), p, name); m != nil {
		ok(w, m)
		return
	}
	ok(w, markerJSON{Name: name, Tx: in.Tx, Reason: in.Reason})
}

func (a *API) markerDelete(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good || !a.needLand(w, r, c, p, "marker", r.PathValue("name")) || !a.gateBlocked(w, r, c, p) {
		return
	}
	who, err := a.trunkActor(r.Context(), c)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	reason := r.URL.Query().Get("reason")
	if err := a.rel.Trunks.DeleteMarker(trunkCtx(r), p, who, strings.TrimPrefix(r.PathValue("name"), "@"), reason); err != nil {
		a.failTrunk(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---------- marcadores protegidos ----------

type protectedMarkersJSON struct {
	Patterns []string `json:"patterns"`
}

func (a *API) protectedGet(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	patterns, err := a.rel.Trunks.Protected(r.Context(), p.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los ajustes.")
		return
	}
	ok(w, protectedMarkersJSON{Patterns: append([]string{}, patterns...)})
}

func (a *API) protectedPut(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectSettings, p) {
		a.deny(w, r, c, authz.ProjectSettings, "project", p.ID.String())
		return
	}
	var in protectedMarkersJSON
	if !decodeBody(w, r, &in) {
		return
	}
	if c, p, good = a.stillMay(w, r, c, p, authz.ProjectSettings); !good { // recibir el cuerpo puede tardar
		return
	}
	if in.Patterns == nil { // un cuerpo sin la lista no quita la protección
		failDetails(w, http.StatusUnprocessableEntity, "invalid", "Falta `patterns`; una lista vacía quita la protección.",
			campoerr.Dato{Field: "patterns", Expected: "una lista"})
		return
	}
	who, err := a.trunkActor(r.Context(), c)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	patterns, err := a.rel.Trunks.SaveProtected(r.Context(), p, who, in.Patterns)
	if err != nil {
		if !trunks.IsUserError(err) {
			fail(w, http.StatusInternalServerError, "server_error", "No se guardaron los ajustes.")
			return
		}
		a.failTrunk(w, err)
		return
	}
	ok(w, protectedMarkersJSON{Patterns: patterns})
}

// ---------- troncos ----------

type graftJSON struct {
	FromTrunk    string `json:"from_trunk"`
	FromTx       uint64 `json:"from_tx"`
	FromTo       uint64 `json:"from_to"`
	FromProposal int    `json:"from_proposal,omitempty"`
	ToTrunk      string `json:"to_trunk"`
	ToTx         uint64 `json:"to_tx"`
	Exact        bool   `json:"exact"`
	Squash       bool   `json:"squash"`
}

type originJSON struct {
	Trunk string `json:"trunk"`
	Tx    uint64 `json:"tx"`
}

type trunkItemJSON struct {
	Name      string      `json:"name"`
	Principal bool        `json:"principal"`
	Purpose   string      `json:"purpose"`
	State     string      `json:"state"` // open | closed
	Tip       uint64      `json:"tip,omitempty"`
	Green     uint64      `json:"green,omitempty"`
	GreenFull uint64      `json:"green_full,omitempty"`
	Incident  bool        `json:"incident,omitempty"`
	Origin    *originJSON `json:"origin,omitempty"`
	Ahead     uint64      `json:"ahead"`  // cambios que faltan por injertar en su origen
	Behind    uint64      `json:"behind"` // cambios que `principal` ganó desde que nació de él
	// AheadUnknown: jig no sabe qué falta por injertar (su origen falta o está roto) y `ahead` no dice nada.
	AheadUnknown bool        `json:"ahead_unknown,omitempty"`
	Owner        string      `json:"owner"`
	OwnerKind    string      `json:"owner_kind"`
	Keep         bool        `json:"keep"`
	BusyFolders  int         `json:"busy_folders"`
	CreatedAt    time.Time   `json:"created_at,omitzero"`
	LastLandAt   time.Time   `json:"last_land_at,omitzero"`
	ClosesAt     time.Time   `json:"closes_at,omitzero"` // cuándo lo cerrará jig si no entra nada (falta si no se cierra solo o una carpeta trabaja en él)
	Proposal     int         `json:"proposal,omitempty"`
	ClosedAt     time.Time   `json:"closed_at,omitzero"`
	CloseWhy     string      `json:"close_reason,omitempty"`
	GraftedTo    string      `json:"grafted_to,omitempty"`
	Grafts       []graftJSON `json:"grafts"` // los que salieron de este tronco y los que entraron a él
}

func graftView(g trunks.Graft) graftJSON {
	return graftJSON{FromTrunk: g.FromTrunk, FromTx: g.FromTx, FromTo: g.FromTo, FromProposal: g.FromProposal, ToTrunk: g.ToTrunk, ToTx: g.ToTx, Exact: g.Exact, Squash: g.Squash}
}

func trunkView(t trunks.Trunk) trunkItemJSON {
	j := trunkItemJSON{
		Name: t.Name, Principal: t.Principal, Purpose: t.Purpose, State: t.State, Tip: t.Tip, Green: t.Green, GreenFull: t.GreenFull, Incident: t.Incident,
		Ahead: t.Ahead, AheadUnknown: t.AheadUnknown, Behind: t.Behind, Owner: t.OwnerName, OwnerKind: t.OwnerKind, Keep: t.Keep, BusyFolders: t.BusyFolders, CreatedAt: t.CreatedAt,
		LastLandAt: t.LastLandAt, ClosesAt: t.ClosesAt, Proposal: t.Proposal, ClosedAt: t.ClosedAt, CloseWhy: t.CloseWhy, GraftedTo: t.GraftedTo, Grafts: []graftJSON{},
	}
	if t.OriginTrunk != "" {
		j.Origin = &originJSON{Trunk: t.OriginTrunk, Tx: t.OriginTx}
	}
	for _, g := range t.GraftsOut {
		j.Grafts = append(j.Grafts, graftView(g))
	}
	for _, g := range t.GraftsIn {
		j.Grafts = append(j.Grafts, graftView(g))
	}
	return j
}

func (a *API) trunkList(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	ctx := r.Context()
	ps, err := a.rel.Principal(ctx, p)
	if err != nil {
		a.failJD(w, err)
		return
	}
	ts, ov, _, err := a.rel.Trunks.List(ctx, p, ps)
	if err != nil {
		a.failTrunk(w, err)
		return
	}
	out := make([]trunkItemJSON, 0, len(ts))
	for _, t := range ts {
		out = append(out, trunkView(t))
	}
	ok(w, trunkListJSON{Trunks: out, Open: ov.Open, Max: ov.Max, Tip: ps.Tip})
}

type trunkListJSON struct {
	Trunks []trunkItemJSON `json:"trunks"`
	Open   int             `json:"open"` // troncos abiertos
	Max    int             `json:"max"`  // el cupo del proyecto
	Tip    uint64          `json:"tip"`  // la punta de principal
}

type trunkIn struct {
	Name    string `json:"name"`
	Purpose string `json:"purpose"`
	// Origin es `tronco@N` o `@N` (vacío: la punta de `principal`).
	Origin string `json:"origin,omitempty"`
	Keep   bool   `json:"keep,omitempty"`
}

func (a *API) trunkCreate(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good || !a.needTrunks(w, r, c, p, "project", p.ID.String()) {
		return
	}
	var in trunkIn
	if !decodeBody(w, r, &in) {
		return
	}
	if c, p, good = a.stillMayTrunks(w, r, c, p, authz.ProjectLand); !good { // recibir el cuerpo puede tardar
		return
	}
	who, err := a.trunkActor(r.Context(), c)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	origin, err := trunks.ParseOrigin(in.Origin)
	if err != nil {
		failField(w, http.StatusUnprocessableEntity, "invalid", err.Error(), err)
		return
	}
	in.Name, in.Purpose = strings.TrimSpace(in.Name), strings.TrimSpace(in.Purpose)
	if err := a.rel.Trunks.Create(r.Context(), p, who, trunks.CreateInput{Name: in.Name, Purpose: in.Purpose, Origin: origin, Keep: in.Keep}); err != nil {
		a.failTrunk(w, err)
		return
	}
	w.WriteHeader(http.StatusCreated)
	if t := a.trunkNow(r.Context(), p, in.Name); t != nil {
		_ = json.NewEncoder(w).Encode(t)
		return
	}
	_ = json.NewEncoder(w).Encode(trunkItemJSON{Name: in.Name, Purpose: in.Purpose, State: "open", Owner: who.Name, Grafts: []graftJSON{}})
}

type trunkCloseIn struct {
	// Reason es el motivo que queda en jig; GraftedTo, el tronco donde terminó el trabajo, si lo hubo.
	Reason    string `json:"reason,omitempty"`
	GraftedTo string `json:"grafted_to,omitempty"`
}

// trunkClose cierra un tronco (`POST …/trunks/{name}/close`; un nombre con barra se escribe con %2F). No se reabre.
func (a *API) trunkClose(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good || !a.needTrunks(w, r, c, p, "trunk", r.PathValue("name")) {
		return
	}
	var in trunkCloseIn
	if r.ContentLength != 0 && !decodeBody(w, r, &in) {
		return
	}
	if c, p, good = a.stillMayTrunks(w, r, c, p, authz.ProjectLand); !good { // recibir el cuerpo puede tardar
		return
	}
	who, err := a.trunkActor(r.Context(), c)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	name := r.PathValue("name")
	if err := a.rel.Trunks.Close(r.Context(), p, who, name, in.Reason, strings.TrimSpace(in.GraftedTo)); err != nil {
		a.failTrunk(w, err)
		return
	}
	if t := a.trunkNow(r.Context(), p, name); t != nil {
		ok(w, t)
		return
	}
	ok(w, trunkItemJSON{Name: name, State: "closed", Grafts: []graftJSON{}})
}

// trunkNow devuelve el tronco tal como quedó (o nil si no se pudo leer).
func (a *API) trunkNow(ctx context.Context, p store.Project, name string) *trunkItemJSON {
	ps, err := a.rel.Principal(ctx, p)
	if err != nil {
		return nil
	}
	ts, _, _, err := a.rel.Trunks.List(ctx, p, ps)
	if err != nil {
		return nil
	}
	for _, t := range ts {
		if t.Name == name {
			j := trunkView(t)
			return &j
		}
	}
	return nil
}
