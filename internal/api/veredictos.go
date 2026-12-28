package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// Revisar una propuesta (docs/diseno/REVISAR-PROPUESTAS.md): GET, POST y DELETE …/proposals/{n}/verdicts,
// POST …/verdicts/{id}/dismiss, y GET y PUT …/proposals/settings.

type verdictIn struct {
	Version int    `json:"version"` // la que se revisó
	Verdict string `json:"verdict"` // approve | request_changes | comment
	Body    string `json:"body,omitempty"`
	// Comments se publican con el veredicto, como una sola revisión y un solo aviso.
	Comments []verdictCommentIn `json:"comments,omitempty"`
}

// verdictCommentIn es un comentario de una revisión, por línea o, sin `line`, sobre el archivo entero: `side` es `new` (por
// omisión) u `old`.
type verdictCommentIn struct {
	Path  string `json:"path"`
	Line  int    `json:"line,omitempty"`
	Side  string `json:"side,omitempty"`
	Start int    `json:"start,omitempty"`
	Body  string `json:"body"`
}

type verdictDismissIn struct {
	Reason string `json:"reason"`
}

type verdictJSON struct {
	ID       string       `json:"id"`
	Reviewer assigneeJSON `json:"reviewer"`
	Version  int          `json:"version"`
	Verdict  string       `json:"verdict"`
	// CommentID es el comentario con el resumen (en …/comments).
	CommentID string    `json:"comment_id,omitempty"`
	At        time.Time `json:"at"`
	// Counts dice si hoy vale para la unión; Why, por qué no (solo a miembros).
	Counts bool   `json:"counts"`
	Why    string `json:"why,omitempty"`
	// BySuggester: quien lo dio había sugerido parte del cambio y no había nadie más que pudiera.
	BySuggester bool `json:"by_suggester,omitempty"`
}

type reviewOut struct {
	Version       int  `json:"version"` // la versión actual: la que hay que mandar al opinar
	Required      bool `json:"required"`
	DismissOnPush bool `json:"dismiss_on_push"`
	Approvals     int  `json:"approvals"`
	// RequiredApprovals son los vistos buenos que hacen falta (0 si el proyecto no los pide).
	RequiredApprovals int      `json:"required_approvals"`
	Blocking          []string `json:"blocking"`
	// Missing dice por qué los veredictos no dejan unir; vacío si dejan.
	Missing  string        `json:"missing,omitempty"`
	Verdicts []verdictJSON `json:"verdicts"`
	// ZoneApprovedBySuggester: quien aprobó la zona que retenía la unión habiendo sugerido parte, porque no había nadie más.
	ZoneApprovedBySuggester string `json:"zone_approved_by_suggester,omitempty"`
}

func verdictView(v proposals.Verdict, member bool) verdictJSON {
	j := verdictJSON{ID: v.ID.String(), Reviewer: assigneeJSON{Handle: v.Handle, Kind: kindOf(v.Kind)}, Version: v.Version, Verdict: v.Verdict, At: v.At, Counts: v.Counts, BySuggester: v.BySuggestion}
	if v.CommentID != nil {
		j.CommentID = v.CommentID.String()
	}
	if member {
		j.Why = v.Why
	}
	return j
}

func (a *API) propVerdicts(w http.ResponseWriter, r *http.Request, c caller) {
	_, pr, good := a.propFor(w, r, c)
	if !good {
		return
	}
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	st, err := a.prop.Props.ReviewState(r.Context(), p, pr)
	if err != nil {
		a.failProp(w, err)
		return
	}
	member := a.member(r.Context(), c, p)
	out := reviewOut{Version: pr.Rev, Required: st.Required, DismissOnPush: st.DismissOnPush, Approvals: st.Approvals, RequiredApprovals: st.Need(),
		Blocking: append([]string{}, st.Blocking...), Verdicts: []verdictJSON{}}
	if pr.State == proposals.StateOpen {
		out.Missing = st.Missing(false)
	}
	for _, v := range st.Standing {
		out.Verdicts = append(out.Verdicts, verdictView(v, member))
	}
	if id := pr.ZoneBySuggester; id != nil {
		if who, err := a.d.Q.GetUser(r.Context(), *id); err == nil {
			out.ZoneApprovedBySuggester = who.Handle
		}
	}
	ok(w, out)
}

// failVerdict responde a lo que puede negar un veredicto: la propuesta, las reglas de participación o la conversación.
func (a *API) failVerdict(w http.ResponseWriter, r *http.Request, c caller, p store.Project, err error) {
	var moved *proposals.ErrVersionChanged
	var user *proposals.Error
	switch {
	case errors.As(err, &moved), errors.As(err, &user), errors.Is(err, proposals.ErrNotFound):
		a.failProp(w, err)
	case community.GateCode(err) != "":
		a.refuseGate(w, r, c, p, err, community.ActComment)
	default:
		a.failConv(w, err)
	}
}

// verdictTarget lee el proyecto, el número y la cuenta de una escritura sobre los veredictos.
func (a *API) verdictTarget(w http.ResponseWriter, r *http.Request, c caller, act authz.Action) (store.Project, int, store.User, bool) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return p, 0, store.User{}, false
	}
	if !a.can(r.Context(), c, act, p) {
		a.deny(w, r, c, act, "project", p.ID.String())
		return p, 0, store.User{}, false
	}
	n, err := strconv.Atoi(r.PathValue("number"))
	if err != nil || n < 1 {
		a.failProp(w, proposals.ErrNotFound)
		return p, 0, store.User{}, false
	}
	u, err := a.d.Q.GetUser(r.Context(), c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return p, 0, u, false
	}
	return p, n, u, true
}

func (a *API) propVerdictPost(w http.ResponseWriter, r *http.Request, c caller) {
	p, n, u, good := a.verdictTarget(w, r, c, authz.ProjectComment)
	if !good {
		return
	}
	if r, good = a.gateWrite(w, r, c, p, community.ActComment); !good {
		return
	}
	var in verdictIn
	if !readJSON(w, r, &in) {
		return
	}
	if in.Version <= 0 {
		failDetails(w, http.StatusUnprocessableEntity, "version_required", "Di en `version` qué versión de la propuesta revisaste.", versionRequired)
		return
	}
	comments, good := a.verdictComments(w, r, p, n, in)
	if !good {
		return
	}
	ctx := audit.WithIP(a.triageCtx(r, c, p), c.ip)
	v, err := a.prop.Props.SubmitVerdict(ctx, p, u, n, proposals.VerdictInput{Version: in.Version, Verdict: in.Verdict, Body: in.Body, Actor: c.actor, Comments: comments})
	if err != nil {
		a.failVerdict(w, r, c, p, err)
		return
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(verdictView(v, a.member(r.Context(), c, p)))
}

// verdictComments ancla en el diff los comentarios que vienen con el veredicto; uno que no caiga en él y no se guarda nada. Si
// la propuesta ya va por otra versión no ancla ninguno: SubmitVerdict lo dice.
func (a *API) verdictComments(w http.ResponseWriter, r *http.Request, p store.Project, n int, in verdictIn) ([]conv.CommentInput, bool) {
	if len(in.Comments) == 0 {
		return nil, true
	}
	if len(in.Comments) > conv.MaxReview {
		fail(w, http.StatusUnprocessableEntity, "invalid", "De una vez caben "+strconv.Itoa(conv.MaxReview)+" comentarios por línea como mucho.")
		return nil, false
	}
	pr, err := a.prop.Props.Get(r.Context(), p, n)
	if err != nil {
		a.failProp(w, err)
		return nil, false
	}
	if pr.Rev != in.Version {
		return nil, true
	}
	diffs := map[string]string{}
	out := make([]conv.CommentInput, len(in.Comments))
	for i, c := range in.Comments {
		side := c.Side
		if side == "" {
			side = "new"
		}
		if c.Line == 0 && c.Start == 0 {
			_, there, err := a.prop.Props.File(r.Context(), p, pr, c.Path, false)
			if err != nil {
				a.failProp(w, err)
				return nil, false
			}
			if !there {
				fail(w, http.StatusUnprocessableEntity, "invalid", "El comentario "+strconv.Itoa(i+1)+" es sobre «"+c.Path+
					"», que no está entre los archivos de la versión "+strconv.Itoa(pr.Rev)+". No se guardó nada.")
				return nil, false
			}
			out[i] = conv.CommentInput{Body: c.Body, Anchor: conv.FileAnchor(uint64(pr.Rev), c.Path)}
			continue
		}
		diff, read := diffs[c.Path]
		if !read {
			text, there, err := a.prop.Props.FileDiff(r.Context(), p, pr, c.Path)
			if err != nil {
				a.failProp(w, err)
				return nil, false
			}
			if there {
				diff, diffs[c.Path] = text, text
			}
		}
		lines, err := conv.RangeFromDiff(diff, side, c.Start, c.Line, 3)
		if diff == "" || err != nil {
			fail(w, http.StatusUnprocessableEntity, "invalid", "El comentario "+strconv.Itoa(i+1)+" (línea "+strconv.Itoa(c.Line)+
				") no cae en el diff de la versión "+strconv.Itoa(pr.Rev)+conv.AnchorHint(diff, c.Path, side)+". No se guardó nada.")
			return nil, false
		}
		out[i] = conv.CommentInput{Body: c.Body, Anchor: &conv.Anchor{Tx: uint64(pr.Rev), Path: c.Path, Side: side, Start: c.Start, Line: c.Line, Ctx: lines}}
	}
	return out, true
}

func (a *API) propVerdictWithdraw(w http.ResponseWriter, r *http.Request, c caller) {
	p, n, u, good := a.verdictTarget(w, r, c, authz.ProjectComment)
	if !good {
		return
	}
	if !a.gateBlocked(w, r, c, p) {
		return
	}
	if err := a.prop.Props.WithdrawVerdict(audit.WithIP(r.Context(), c.ip), p, u, n); err != nil {
		a.failVerdict(w, r, c, p, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) propVerdictDismiss(w http.ResponseWriter, r *http.Request, c caller) {
	p, n, u, good := a.verdictTarget(w, r, c, authz.ProjectSettings)
	if !good {
		return
	}
	if !c.actor.IsHuman() {
		fail(w, http.StatusForbidden, "people_only", "Un veredicto lo descarta una persona, no un agente.")
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		a.failConv(w, conv.ErrNotFound)
		return
	}
	var in verdictDismissIn
	if !readJSON(w, r, &in) {
		return
	}
	if err := a.prop.Props.DismissVerdict(audit.WithIP(r.Context(), c.ip), p, u, n, id, in.Reason); err != nil {
		a.failVerdict(w, r, c, p, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type proposalSettingsIn struct {
	ReviewRequired      *bool `json:"review_required,omitempty"` // sin mandarlo, se queda como está
	ReviewDismissOnPush *bool `json:"review_dismiss_on_push,omitempty"`
	ReviewMin           *int  `json:"review_min,omitempty"` // de 1 a 6
	// Pedir sola la revisión a los responsables de CODEOWNERS.
	ReviewAskOwners *bool `json:"review_ask_owners,omitempty"`
	// Etiquetas automáticas por ruta, una regla «patrón = etiqueta» por línea; "" las quita. Solo una persona.
	LabelRules *string `json:"label_rules,omitempty"`
	// Días sin actividad tras los que se recuerda a quien tiene pendiente revisar; 0 lo apaga. Solo una persona.
	ReviewReminderDays *int `json:"review_reminder_days,omitempty"`
	// No unir con conversaciones por línea sin resolver. Un agente puede encenderlo, no apagarlo.
	RequireResolved *bool `json:"require_resolved,omitempty"`
	// El cierre de las propuestas sin movimiento: encendido, días sin actividad antes del aviso (7 a 365) y días más hasta
	// cerrarla (1 a 365). Solo una persona.
	StaleEnabled   *bool `json:"stale_enabled,omitempty"`
	StaleDays      *int  `json:"stale_days,omitempty"`
	StaleCloseDays *int  `json:"stale_close_days,omitempty"`
}

type proposalSettingsJSON struct {
	ReviewRequired      bool   `json:"review_required"`
	ReviewDismissOnPush bool   `json:"review_dismiss_on_push"`
	ReviewMin           int    `json:"review_min"`
	ReviewAskOwners     bool   `json:"review_ask_owners"`
	LabelRules          string `json:"label_rules"`
	ReviewReminderDays  int    `json:"review_reminder_days"`
	RequireResolved     bool   `json:"require_resolved"`
	StaleEnabled        bool   `json:"stale_enabled"`
	StaleDays           int    `json:"stale_days"`
	StaleCloseDays      int    `json:"stale_close_days"`
}

// writeSettings contesta los ajustes: los de revisión, que ya se tienen, y las reglas por ruta, que se leen.
func (a *API) writeSettings(w http.ResponseWriter, r *http.Request, p store.Project, v proposals.ReviewSettings) {
	rules, err := a.prop.Props.LabelRules(r.Context(), p)
	if err != nil {
		a.failProp(w, err)
		return
	}
	days, err := a.prop.Props.ReviewReminderDays(r.Context(), p)
	if err != nil {
		a.failProp(w, err)
		return
	}
	resolved, err := a.prop.Props.ProjectRequiresResolved(r.Context(), p)
	if err != nil {
		a.failProp(w, err)
		return
	}
	stale, err := a.prop.Props.StaleSettings(r.Context(), p)
	if err != nil {
		a.failProp(w, err)
		return
	}
	ok(w, proposalSettingsJSON{RequireResolved: resolved, StaleEnabled: stale.Enabled, StaleDays: stale.Days, StaleCloseDays: stale.CloseDays, ReviewRequired: v.Required, ReviewDismissOnPush: v.DismissOnPush, ReviewMin: max(v.MinApprovals, 1), ReviewAskOwners: v.AskOwners, LabelRules: rules, ReviewReminderDays: days})
}

// settingsTarget es el proyecto de quien puede ver y cambiar los ajustes de revisión: como en la web, quien lo mantiene.
func (a *API) settingsTarget(w http.ResponseWriter, r *http.Request, c caller) (store.Project, proposals.ReviewSettings, bool) {
	var now proposals.ReviewSettings
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return p, now, false
	}
	if !a.can(r.Context(), c, authz.ProjectSettings, p) {
		a.deny(w, r, c, authz.ProjectSettings, "project", p.ID.String())
		return p, now, false
	}
	now, err := a.prop.Props.ProjectReviewSettings(r.Context(), p)
	if err != nil {
		a.failProp(w, err)
		return p, now, false
	}
	return p, now, true
}

func (a *API) propSettingsGet(w http.ResponseWriter, r *http.Request, c caller) {
	p, now, good := a.settingsTarget(w, r, c)
	if !good {
		return
	}
	a.writeSettings(w, r, p, now)
}

func (a *API) propSettingsPut(w http.ResponseWriter, r *http.Request, c caller) {
	p, now, good := a.settingsTarget(w, r, c)
	if !good || !a.gateBlocked(w, r, c, p) {
		return
	}
	var in proposalSettingsIn
	if !readJSON(w, r, &in) {
		return
	}
	next := now
	if in.ReviewRequired != nil {
		next.Required = *in.ReviewRequired
	}
	if in.ReviewDismissOnPush != nil {
		next.DismissOnPush = *in.ReviewDismissOnPush
	}
	if in.ReviewMin != nil {
		if *in.ReviewMin < 1 || *in.ReviewMin > proposals.MaxMinApprovals {
			failDetails(w, http.StatusUnprocessableEntity, "invalid", "`review_min` va de 1 a 6.",
				campoerr.Dato{Field: "review_min", Min: 1, Max: proposals.MaxMinApprovals})
			return
		}
		next.MinApprovals = *in.ReviewMin
	}
	if in.ReviewAskOwners != nil {
		next.AskOwners = *in.ReviewAskOwners
	}
	staleAsked := in.StaleEnabled != nil || in.StaleDays != nil || in.StaleCloseDays != nil
	if next != now || in.LabelRules != nil || in.ReviewReminderDays != nil || in.RequireResolved != nil || staleAsked {
		u, err := a.d.Q.GetUser(r.Context(), c.actor.ID)
		if err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
			return
		}
		ctx := audit.WithIP(r.Context(), c.ip)
		// Lo que solo cambia una persona va primero: a un agente se le niega antes de guardar nada.
		if staleAsked {
			st, err := a.prop.Props.StaleSettings(ctx, p)
			if err != nil {
				a.failProp(w, err)
				return
			}
			if in.StaleEnabled != nil {
				st.Enabled = *in.StaleEnabled
			}
			if in.StaleDays != nil {
				st.Days = *in.StaleDays
			}
			if in.StaleCloseDays != nil {
				st.CloseDays = *in.StaleCloseDays
			}
			if err := a.prop.Props.ChangeStaleSettings(ctx, p, u, st); err != nil {
				a.failProp(w, err)
				return
			}
		}
		if in.ReviewReminderDays != nil {
			if err := a.prop.Props.SetReviewReminderDays(ctx, p, u, *in.ReviewReminderDays); err != nil {
				a.failProp(w, err)
				return
			}
		}
		// Primero las reglas por ruta: si las pide un agente o no se entienden, que no quede guardado a medias lo demás.
		if in.LabelRules != nil {
			if err := a.prop.Props.SetLabelRules(ctx, p, u, *in.LabelRules); err != nil {
				a.failProp(w, err)
				return
			}
		}
		if in.RequireResolved != nil {
			if err := a.prop.Props.ChangeRequireResolved(ctx, p, u, *in.RequireResolved); err != nil {
				a.failProp(w, err)
				return
			}
		}
		if next != now {
			if err := a.prop.Props.SaveReviewSettings(ctx, p, u, next); err != nil {
				a.failProp(w, err)
				return
			}
		}
	}
	a.writeSettings(w, r, p, next)
}
