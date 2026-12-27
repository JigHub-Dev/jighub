package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// Cambiar varios issues a la vez: lo mismo que la barra de lote de la web, más mover en bloque a otro proyecto. Meterlos en la
// cola de agentes (action=queue) es, como ponerlos de uno en uno, de una persona.
//
//	POST .../issues/bulk  {"numbers": [1,2], "action": "label", "value": "fallo"}

// issueBulkMax es cuántos issues entran en una petición.
const issueBulkMax = 100

type issueBulkIn struct {
	Numbers []int `json:"numbers,omitempty"`
	// Plan: en vez de numbers, lo que cuelga de ese issue (issues.PlanTargets).
	Plan   int    `json:"plan,omitempty"`
	Action string `json:"action"`
	Value  string `json:"value,omitempty"`
	// DryRun dice qué cambiaría y qué fallaría, sin escribir nada.
	DryRun bool `json:"dry_run,omitempty"`
}

type issueBulkFailure struct {
	Number  int    `json:"number"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

type issueBulkMoved struct {
	From   int `json:"from"`
	Number int `json:"number"`
}

type issueBulkOut struct {
	Done    []int              `json:"done"`
	Skipped []int              `json:"skipped"` // ya estaban así
	Failed  []issueBulkFailure `json:"failed"`
	Project string             `json:"project,omitempty"` // destino, al mover
	Moved   []issueBulkMoved   `json:"moved,omitempty"`
	// DryRun: no se escribió nada; done son los que cambiarían.
	DryRun bool `json:"dry_run,omitempty"`
	// Transfers, con dry_run al mover, dice qué viajaría y qué se perdería de cada uno.
	Transfers []issueBulkTransfer `json:"transfers,omitempty"`
}

type issueBulkTransfer struct {
	Number        int      `json:"number"`
	Comments      int      `json:"comments"`
	LostLabels    []string `json:"lost_labels,omitempty"`
	LostMilestone string   `json:"lost_milestone,omitempty"`
}

// errorCapture recoge lo que failIssue contestaría, para decirlo por issue con las mismas palabras y códigos.
type errorCapture struct {
	header http.Header
	body   bytes.Buffer
}

func (e *errorCapture) Header() http.Header         { return e.header }
func (e *errorCapture) WriteHeader(int)             {}
func (e *errorCapture) Write(b []byte) (int, error) { return e.body.Write(b) }

func (a *API) issueBulkFailure(n int, err error) issueBulkFailure {
	w := &errorCapture{header: http.Header{}}
	a.failQueue(w, err) // lo que no es de la cola cae en failIssue
	var out struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(w.body.Bytes(), &out) != nil || out.Error.Code == "" {
		return issueBulkFailure{Number: n, Code: "server_error", Message: "No se pudo completar la operación."}
	}
	return issueBulkFailure{Number: n, Code: out.Error.Code, Message: out.Error.Message}
}

// spokenFailure es el fallo de un issue en el idioma de quien llama.
func spokenFailure(w http.ResponseWriter, f issueBulkFailure) issueBulkFailure {
	f.Message = said(w, f.Message)
	return f
}

// issueBulkValue comprueba la acción y deja `value` como lo entiende issues.Bulk, antes de cambiar nada. false: ya contestó.
func (a *API) issueBulkValue(ctx context.Context, w http.ResponseWriter, cp conv.Project, action, value string) (string, bool) {
	invalid := func(msg string, allowed ...string) (string, bool) {
		failDetails(w, http.StatusUnprocessableEntity, "invalid", msg, campoerr.Dato{Field: "value", Allowed: allowed})
		return "", false
	}
	switch action {
	case "close":
		if value != "" && value != issues.Resolved && value != issues.NotPlanned {
			return invalid("Al cerrar varios, value es resolved o not_planned.", issues.Resolved, issues.NotPlanned)
		}
	case "reopen", "dequeue":
		return "", true
	case "label", "unlabel":
		if value == "" {
			return invalid("Falta value: el nombre de la etiqueta.")
		}
		ids, err := a.labelIDs(ctx, cp, []string{value})
		if err != nil {
			a.failIssue(w, err)
			return "", false
		}
		return ids[0].String(), true
	case "assign", "unassign":
		if value = strings.TrimPrefix(value, "@"); value == "" {
			return invalid("Falta value: la persona o el agente.")
		}
		if action == "assign" {
			if err := a.iss.Issues.CheckAssignees(ctx, cp, []string{value}); err != nil {
				a.failIssue(w, err)
				return "", false
			}
		}
	case "milestone":
		if value != "" {
			m, err := a.milestoneByTitle(ctx, cp, value)
			if err != nil {
				a.failIssue(w, err)
				return "", false
			}
			return m.ID.String(), true
		}
	case "status":
		if value != "todo" && value != "doing" && value != "review" {
			return invalid("value es todo, doing o review.", issues.Statuses...)
		}
	case "type": // vacío lo quita
		if value != "" {
			if _, err := a.typeByName(ctx, cp, value); err != nil {
				a.failIssue(w, err)
				return "", false
			}
		}
	case "estimate": // vacío la quita
		scale, err := a.iss.Issues.EstimateScale(ctx, cp.ID)
		if err == nil {
			_, err = issues.ParseEstimate(scale, value)
		}
		if err != nil {
			a.failIssue(w, err)
			return "", false
		}
	case "due_on": // vacío la quita
		if _, err := issues.ParseDue(value); err != nil {
			a.failIssue(w, err)
			return "", false
		}
	case "queue": // vacío es normal
		if _, err := issues.ParsePriority(value); err != nil {
			return invalid(err.Error())
		}
	case "parent", "blocked_by":
		if n, err := strconv.Atoi(strings.TrimPrefix(value, "#")); err != nil || n <= 0 {
			return invalid("value es el número del otro issue.")
		}
	default:
		failDetails(w, http.StatusUnprocessableEntity, "invalid", "action es close, reopen, label, unlabel, assign, unassign, milestone, status, type, estimate, due_on, parent, blocked_by, queue, dequeue o transfer.",
			campoerr.Dato{Field: "action", Allowed: strings.Split("close reopen label unlabel assign unassign milestone status type estimate due_on parent blocked_by queue dequeue transfer", " ")})
		return "", false
	}
	return value, true
}

// issueBulk: POST /issues/bulk. Pide project.land; al mover, también en el destino.
func (a *API) issueBulk(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	ctx := r.Context()
	if !a.can(ctx, c, authz.ProjectLand, p) {
		a.deny(w, r, c, authz.ProjectLand, "project", p.ID.String())
		return
	}
	var in issueBulkIn
	if !readJSON(w, r, &in) {
		return
	}
	if (in.Action == "queue" || in.Action == "dequeue") && !c.actor.IsHuman() {
		fail(w, http.StatusForbidden, "forbidden", "Solo una persona pone, ordena o saca issues de la cola.")
		return
	}
	nums := slices.Clone(in.Numbers)
	slices.Sort(nums)
	nums = slices.Compact(nums)
	if in.Plan != 0 {
		if in.Plan < 0 || len(nums) != 0 {
			failDetails(w, http.StatusUnprocessableEntity, "invalid", "Di numbers o plan, no los dos.", campoerr.Dato{Field: "plan"})
			return
		}
	} else if len(nums) == 0 || len(nums) > issueBulkMax || nums[0] <= 0 {
		failDetails(w, http.StatusUnprocessableEntity, "invalid", "numbers lleva entre 1 y 100 números de issue.",
			campoerr.Dato{Field: "numbers", Min: 1, Max: issueBulkMax})
		return
	}
	value := strings.TrimSpace(in.Value)
	var dest store.Project
	if in.Action == "transfer" {
		value = slugInOrg(org.Slug, value)
		if value == "" {
			failDetails(w, http.StatusUnprocessableEntity, "invalid", "Falta value: el proyecto al que se mueven.",
				campoerr.Dato{Field: "value", Expected: "el slug del proyecto de destino"})
			return
		}
		var err error
		dest, err = a.d.Q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: value})
		if sinLeer(w, r, err) {
			return
		}
		if err != nil || !a.can(ctx, c, authz.ProjectRead, dest) {
			fail(w, http.StatusNotFound, "not_found", "No existe ese proyecto en la organización o no tienes acceso.")
			return
		}
		if !a.can(ctx, c, authz.ProjectLand, dest) {
			a.deny(w, r, c, authz.ProjectLand, "project", dest.ID.String())
			return
		}
		if dest.ID == p.ID {
			a.failIssue(w, issues.ErrTransferSame)
			return
		}
	} else if in.Action == "assign" || in.Action == "unassign" {
		if value, good = a.issueBulkValue(ctx, w, cp, in.Action, c.ownName(value)); !good {
			return
		}
	} else if value, good = a.issueBulkValue(ctx, w, cp, in.Action, value); !good {
		return
	}
	var unchanged []int // del plan, los que ya están en la cola
	if in.Plan != 0 {
		var err error
		nums, unchanged, err = a.iss.Issues.PlanTargets(ctx, cp, in.Plan, in.Action, value)
		switch {
		case errors.Is(err, issues.ErrPlanBulk):
			failDetails(w, http.StatusUnprocessableEntity, "invalid", err.Error(), campoerr.Dato{Field: "plan"})
			return
		case err != nil:
			a.failIssue(w, err)
			return
		case len(nums) > issueBulkMax:
			failDetails(w, http.StatusUnprocessableEntity, "invalid", "El plan tiene "+strconv.Itoa(len(nums))+" issues y en lote van 100 como mucho: di numbers por tandas.",
				campoerr.Dato{Field: "plan", Max: issueBulkMax})
			return
		}
	}
	if in.DryRun && in.Action != "transfer" && !issues.Plannable(in.Action) {
		failDetails(w, http.StatusUnprocessableEntity, "invalid", "dry_run no sabe simular parent, blocked_by, queue ni dequeue: dependen de lo que pase con los anteriores. No se cambió nada.",
			campoerr.Dato{Field: "dry_run", Expected: "false con esta acción"})
		return
	}
	// Como en PATCH y en PUT …/queue: cambiar el estado y encolar pasan la puerta de participación; lo que es triaje, no.
	if in.Action == "close" || in.Action == "reopen" || in.Action == "queue" || in.Action == "dequeue" {
		if _, good = a.gateWrite(w, r, c, p, community.ActComment); !good {
			return
		}
	}
	ctx = conv.WithModerator(ctx) // quien hace triaje escribe también en lo bloqueado

	out := issueBulkOut{Done: []int{}, Skipped: []int{}, Failed: []issueBulkFailure{}}
	// Un número que no es un issue se dice aquí: etiquetar no lo comprobaría.
	var exist []int
	for _, n := range nums {
		if _, err := a.iss.Issues.Load(ctx, cp, n); err != nil {
			out.Failed = append(out.Failed, spokenFailure(w, a.issueBulkFailure(n, err)))
			continue
		}
		exist = append(exist, n)
	}
	var res issues.BulkResult
	out.DryRun = in.DryRun
	if in.DryRun && in.Action == "transfer" {
		dcp := conv.Project{ID: dest.ID, OrgID: org.ID, OrgSlug: org.Slug, Slug: dest.Slug}
		var each map[int]issues.TransferResult
		res, each = a.iss.Issues.PlanTransferMany(ctx, cp, exist, dcp, c.convActor())
		out.Project = dest.Slug
		for _, n := range res.Done {
			out.Transfers = append(out.Transfers, issueBulkTransfer{Number: n, Comments: each[n].Comments, LostLabels: each[n].LostLabels, LostMilestone: each[n].LostMilestone})
		}
	} else if in.DryRun {
		res = a.iss.Issues.PlanBulk(ctx, cp, exist, issues.BulkAction{Do: in.Action, Value: value})
	} else if in.Action == "transfer" {
		dcp := conv.Project{ID: dest.ID, OrgID: org.ID, OrgSlug: org.Slug, Slug: dest.Slug}
		res = a.iss.Issues.TransferMany(ctx, cp, exist, dcp, c.convActor())
		out.Project = dest.Slug
		for _, n := range res.Done {
			out.Moved = append(out.Moved, issueBulkMoved{From: n, Number: res.Moved[n]})
			a.au.Log(ctx, audit.Event{
				OrgID: &org.ID, Action: audit.IssueTransferred, ResourceKind: "issue", IP: c.ip,
				ResourceID: org.Slug + "/" + p.Slug + "#" + strconv.Itoa(n),
				Detail:     map[string]any{"destino": org.Slug + "/" + dest.Slug + "#" + strconv.Itoa(res.Moved[n]), "origen": "api"},
			}.By(c.actor))
		}
	} else {
		res = a.iss.Issues.Bulk(ctx, cp, exist, c.convActor(), issues.BulkAction{Do: in.Action, Value: value})
	}
	out.Done = append(out.Done, res.Done...)
	out.Skipped = append(append(out.Skipped, unchanged...), res.Skipped...)
	slices.Sort(out.Skipped)
	for n := range res.Failed {
		out.Failed = append(out.Failed, spokenFailure(w, a.issueBulkFailure(n, res.Errs[n])))
	}
	slices.SortFunc(out.Failed, func(x, y issueBulkFailure) int { return x.Number - y.Number })
	ok(w, out)
}
