package api

// Poner al día una propuesta y aplicar sugerencias de código, en una propuesta y en un cambio @N (en la web, «Poner al día» y
// «Aplicar sugerencia»). La lógica es la del servicio (internal/proposals) y los permisos, los de la web: en la propuesta, quien
// la propuso o quien puede unir; sobre un cambio, quien puede unir.

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/escritura"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

func (a *API) suggestionRoutes() {
	b := "/api/v1/projects/{org}/{project}/proposals/{number}"
	a.handle("POST "+b+"/update", a.need(a.propUpdate))
	a.handle("GET "+b+"/suggestions", a.any(a.propSuggestions))
	a.handle("POST "+b+"/suggestions", a.need(a.propApplySuggestions))
	ch := "/api/v1/projects/{org}/{project}/changes/{tx}/suggestions"
	a.handle("GET "+ch, a.any(a.changeSuggestions))
	a.handle("POST "+ch, a.need(a.changeApplySuggestions))
}

type propUpdateIn struct {
	Version int `json:"version"` // la versión de la que partes (`version` de la propuesta): si ya hay otra, no se toca
}

type suggestionJSON struct {
	ID    string `json:"id"` // el del comentario que la propone
	Rev   int    `json:"rev"`
	Block int    `json:"block"` // cuál de los bloques de ese comentario
	Path  string `json:"path"`
	Start int    `json:"start,omitempty"`
	Line  int    `json:"line"`
	By    string `json:"by"`
	// Original son las líneas comentadas y Lines lo que se propone en su lugar.
	Original   string   `json:"original"`
	Lines      []string `json:"lines"`
	HiddenText bool     `json:"hidden_text,omitempty"` // lleva algo que la web no enseña
}

type suggestionsJSON struct {
	Version     int              `json:"version,omitempty"` // la de la propuesta que se mira
	Suggestions []suggestionJSON `json:"suggestions"`
	More        bool             `json:"more,omitempty"` // hay hilos más antiguos que no se miraron
}

type suggestionPickIn struct {
	ID    string `json:"id"`
	Rev   int    `json:"rev"` // la que se vio: si el comentario se editó después, no se aplica
	Block int    `json:"block,omitempty"`
}

type applySuggestionsIn struct {
	Version     int                `json:"version,omitempty"` // en una propuesta, la versión que se miraba
	Suggestions []suggestionPickIn `json:"suggestions"`
	Motive      string             `json:"motive,omitempty"` // por qué; queda en la nota de la versión o en las notas del cambio
	// AllowSecrets confirma las rutas de un 422 `possible_secret`, como en `POST …/commits`.
	AllowSecrets []string `json:"allow_secrets,omitempty"`
}

// failSuggestion es failProp más el freno de claves, que dice qué rutas confirmar.
func (a *API) failSuggestion(w http.ResponseWriter, err error) {
	var no *escritura.Refusal
	if errors.As(err, &no) {
		failDetails(w, no.Status, no.Code, no.Msg, commitProblems{Paths: no.Paths})
		return
	}
	a.failProp(w, err)
}

type changeAppliedJSON struct {
	Tx              uint64 `json:"tx"`
	PendingApproval string `json:"pending_approval,omitempty"` // no entró: espera esa aprobación de zona
	URL             string `json:"url,omitempty"`              // la ficha del @N en el que entraron
	// Zones y Next van con pending_approval: qué zona lo retiene y qué hacer.
	Zones []string `json:"zones,omitempty"`
	Next  string   `json:"next,omitempty"`
}

// picks lee las elegidas; un identificador que no lo es queda como uno que no existe.
func (in applySuggestionsIn) picks() []proposals.SuggestionPick {
	out := make([]proposals.SuggestionPick, 0, min(len(in.Suggestions), proposals.MaxSuggestions+1))
	for _, s := range in.Suggestions {
		id, err := uuid.Parse(s.ID)
		if err != nil {
			id = uuid.Nil
		}
		out = append(out, proposals.SuggestionPick{ID: id, Block: s.Block, Rev: s.Rev})
		if len(out) > proposals.MaxSuggestions { // con una de más basta para decir que no
			break
		}
	}
	return out
}

func (a *API) propUpdate(w http.ResponseWriter, r *http.Request, c caller) {
	_, pr, good := a.propFor(w, r, c)
	if !good {
		return
	}
	org, p, _, _ := a.projectFor(w, r, c)
	if !a.can(r.Context(), c, authz.ProjectPropose, p) || !a.canTouch(r, c, pr, p) {
		a.deny(w, r, c, authz.ProjectPropose, "proposal", strconv.Itoa(pr.Number))
		return
	}
	if !a.gateBlocked(w, r, c, p) {
		return
	}
	var in propUpdateIn
	if !decodeBody(w, r, &in) {
		return
	}
	if c, p, good = a.stillMay(w, r, c, p, authz.ProjectPropose); !good { // recibir el cuerpo puede tardar
		return
	}
	if !a.canTouch(r, c, pr, p) {
		a.deny(w, r, c, authz.ProjectPropose, "proposal", strconv.Itoa(pr.Number))
		return
	}
	if in.Version <= 0 {
		failDetails(w, http.StatusUnprocessableEntity, "version_required", "Di en `version` de qué versión de la propuesta partes.", versionRequired)
		return
	}
	u, err := a.d.Q.GetUser(r.Context(), c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	out, err := a.prop.Props.Rebase(r.Context(), p, u, pr.Number, in.Version)
	if err != nil {
		a.failProp(w, err)
		return
	}
	ok(w, a.propView(a.projectBase(org.Slug, p.Slug), out))
}

func (a *API) listSuggestions(w http.ResponseWriter, r *http.Request, c caller, sub conv.Subject, version int) {
	var viewer *uuid.UUID
	if !c.actor.IsAnonymous() {
		viewer = &c.actor.ID
	}
	open, more, err := a.prop.Props.OpenSuggestions(r.Context(), sub, viewer)
	if err != nil {
		a.failProp(w, err)
		return
	}
	out := suggestionsJSON{Version: version, Suggestions: []suggestionJSON{}, More: more}
	for _, o := range open {
		an := o.Root.Anchor
		out.Suggestions = append(out.Suggestions, suggestionJSON{ID: o.Root.ID.String(), Rev: o.Root.Rev, Block: o.Block, Path: an.Path, Start: an.Start, Line: an.Line,
			By: o.Root.Author.Name, Original: o.Original, Lines: o.Lines, HiddenText: hiddenLines(o.Original, strings.Join(o.Lines, "\n"))})
	}
	ok(w, out)
}

func (a *API) propSuggestions(w http.ResponseWriter, r *http.Request, c caller) {
	_, pr, good := a.propFor(w, r, c)
	if !good {
		return
	}
	_, _, cp, _ := a.projectFor(w, r, c)
	a.listSuggestions(w, r, c, proposals.Subject(cp, pr.Number), pr.Rev)
}

func (a *API) changeSuggestions(w http.ResponseWriter, r *http.Request, c caller) {
	_, _, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	tx, good := txParam(w, r)
	if !good {
		return
	}
	a.listSuggestions(w, r, c, a.landSubject(cp, tx), 0)
}

// suggestionsDone deja la nota en cada hilo y lo resuelve, si el token puede comentar. Lo aplicado ya entró: un fallo se anota.
func (a *API) suggestionsDone(r *http.Request, c caller, p store.Project, sub conv.Subject, sgs []proposals.Suggestion, where string) {
	if !a.can(r.Context(), c, authz.ProjectComment, p) {
		return
	}
	for _, sg := range sgs {
		for _, err := range a.prop.Props.SuggestionDone(r.Context(), sub, c.convActor(), sg.ID, proposals.AppliedNote(where, len(sgs))) {
			slog.WarnContext(r.Context(), "api: la sugerencia se aplicó, pero su hilo no quedó al día", "error", err)
		}
	}
}

func (a *API) propApplySuggestions(w http.ResponseWriter, r *http.Request, c caller) {
	_, pr, good := a.propFor(w, r, c)
	if !good {
		return
	}
	org, p, cp, _ := a.projectFor(w, r, c)
	if !a.can(r.Context(), c, authz.ProjectPropose, p) || !a.canTouch(r, c, pr, p) {
		a.deny(w, r, c, authz.ProjectPropose, "proposal", strconv.Itoa(pr.Number))
		return
	}
	if !a.gateBlocked(w, r, c, p) {
		return
	}
	var in applySuggestionsIn
	if !decodeBody(w, r, &in) {
		return
	}
	if c, p, good = a.stillMay(w, r, c, p, authz.ProjectPropose); !good {
		return
	}
	if !a.canTouch(r, c, pr, p) {
		a.deny(w, r, c, authz.ProjectPropose, "proposal", strconv.Itoa(pr.Number))
		return
	}
	if in.Version <= 0 {
		failDetails(w, http.StatusUnprocessableEntity, "version_required", "Di en `version` qué versión de la propuesta mirabas.", versionRequired)
		return
	}
	u, err := a.d.Q.GetUser(r.Context(), c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	// La memoria se pide antes del cerrojo: con él en la mano no se espera.
	ctx, release, err := a.prop.Props.ReserveChange(r.Context(), pr)
	if err != nil {
		a.failProp(w, err)
		return
	}
	defer release()
	r = r.WithContext(ctx)
	sub := proposals.Subject(cp, pr.Number)
	defer a.prop.Props.LockSuggestions(sub.Project.ID, sub.Kind, sub.Key)()
	sgs, err := a.prop.Props.PickSuggestions(r.Context(), sub, c.actor.ID, in.picks())
	if err != nil {
		a.failProp(w, err)
		return
	}
	out, err := a.prop.Props.ApplySuggestion(proposals.WithSecretsAllowed(proposals.WithWhy(r.Context(), in.Motive), in.AllowSecrets), p, u, pr.Number, in.Version, sgs...)
	if err != nil {
		a.failSuggestion(w, err)
		return
	}
	a.suggestionsDone(r, c, p, sub, sgs, "en la versión "+strconv.Itoa(out.Rev)+" de la propuesta")
	ok(w, a.propView(a.projectBase(org.Slug, p.Slug), out))
}

func (a *API) changeApplySuggestions(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectLand, p) {
		a.deny(w, r, c, authz.ProjectLand, "project", p.ID.String())
		return
	}
	tx, good := txParam(w, r)
	if !good {
		return
	}
	var in applySuggestionsIn
	if !decodeBody(w, r, &in) {
		return
	}
	if c, p, good = a.stillMay(w, r, c, p, authz.ProjectLand); !good {
		return
	}
	if !a.canEnter(w, r, c, p) {
		return
	}
	u, err := a.d.Q.GetUser(r.Context(), c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	ctx, release, err := proposals.ReserveFiles(r.Context(), min(len(in.Suggestions), proposals.MaxSuggestions)) // antes del cerrojo
	if err != nil {
		a.failProp(w, err)
		return
	}
	defer release()
	r = r.WithContext(ctx)
	sub := a.landSubject(cp, tx)
	defer a.prop.Props.LockSuggestions(sub.Project.ID, sub.Kind, sub.Key)()
	sgs, err := a.prop.Props.PickSuggestions(r.Context(), sub, c.actor.ID, in.picks())
	if err != nil {
		a.failProp(w, err)
		return
	}
	for i := range sgs {
		sgs[i].At = tx
	}
	why, err := a.prop.Props.ChangeSuggestionVeto(r.Context(), p, u, sgs)
	if err != nil {
		a.failProp(w, err)
		return
	}
	if why != "" {
		fail(w, http.StatusForbidden, "forbidden", why)
		return
	}
	out, err := a.prop.Props.ApplySuggestionToChange(proposals.WithSecretsAllowed(proposals.WithWhy(audit.WithIP(r.Context(), c.ip), in.Motive), in.AllowSecrets), p, u, sgs...)
	if err != nil {
		a.failSuggestion(w, err)
		return
	}
	a.au.Log(r.Context(), audit.Event{OrgID: &p.OrgID, Action: "code.suggestion", ResourceKind: "project", ResourceID: p.ID.String(),
		Detail: map[string]any{"paths": proposals.SuggestionPaths(sgs), "from_tx": tx, "tx": out.Tx, "approval": out.Approval,
			"suggested_by": strings.Join(proposals.Suggesters(sgs), ", "), "count": len(sgs), "origen": "api"}, IP: c.ip}.By(c.actor))
	where := "en @" + strconv.FormatUint(out.Tx, 10)
	if out.Approval != "" {
		where = "al enviarla al tronco, donde espera la aprobación de una zona protegida"
	}
	a.suggestionsDone(r, c, p, sub, sgs, where)
	applied := changeAppliedJSON{Tx: out.Tx, PendingApproval: out.Approval}
	if out.Approval != "" {
		applied.Zones, applied.Next = a.heldNext(r.Context(), c, p, "", out.Approval)
	}
	if out.Tx > 0 && out.Approval == "" {
		applied.URL = a.projectBase(r.PathValue("org"), p.Slug) + "/cambio/" + strconv.FormatUint(out.Tx, 10)
	}
	ok(w, applied)
}
