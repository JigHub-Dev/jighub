package api

// Los asignados de un archivo ya importado, a cuentas de aquí: POST …/issue-imports/{id}/assignees (`jh org importar --cuentas`).
// El archivo solo trae nombres, que al entrar quedan como texto; aquí quien lo subió dice a qué cuenta va cada uno. Solo se
// asignan las que el proyecto ya admite como responsables, sin avisos ni eventos.

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/conv"
	"jighub/internal/issueload"
	"jighub/internal/issues"
	"jighub/internal/store"
)

const (
	issueAssignMax        = 1000 // issues por petición
	issueAssignMaxHandles = 10   // cuentas por issue
)

type issueAssignIn struct {
	Assignees []issueAssigneesIn `json:"assignees"`
}

type issueAssigneesIn struct {
	Number  int      `json:"number"`
	Handles []string `json:"handles"`
}

type issueAssignJSON struct {
	Assigned int      `json:"assigned"`
	Left     []string `json:"left"` // cuentas que no existen o el proyecto no admite como responsables
}

func (a *API) issueImportAssignees(w http.ResponseWriter, r *http.Request, c caller) {
	_, org, p, u, good := a.importWriting(w, r, c)
	if !good {
		return
	}
	if !c.actor.IsHuman() || a.iss.Issues == nil {
		fail(w, http.StatusForbidden, "forbidden", "Los asignados de un archivo los enlaza una persona.")
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		failIssueFile(w, issueload.ErrNotFound)
		return
	}
	row, err := a.d.Q.GetFileImport(r.Context(), id)
	switch {
	case errors.Is(err, pgx.ErrNoRows) || err == nil && (row.ProjectID != p.ID || row.RequestedBy != u.ID):
		failIssueFile(w, issueload.ErrNotFound)
		return
	case err != nil:
		failIssueFile(w, err)
		return
	case row.State != "done":
		failIssueFile(w, issueload.ErrNotReady)
		return
	}
	var in issueAssignIn
	if !readBody(w, r, &in, bodyRules{max: 1 << 20, strict: true}) {
		return
	}
	if len(in.Assignees) > issueAssignMax {
		fail(w, http.StatusUnprocessableEntity, "invalid", "Van demasiados issues en una petición.")
		return
	}
	cp := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: org.Slug, Slug: p.Slug}
	out := issueAssignJSON{Left: []string{}}
	for _, x := range in.Assignees {
		if x.Number < 1 || x.Number > 1<<30 {
			continue
		}
		issue, err := a.d.Q.GetIssue(r.Context(), store.GetIssueParams{ProjectID: p.ID, Number: int32(x.Number)})
		if errors.Is(err, pgx.ErrNoRows) || err == nil && !issue.ImportedAt.Valid { // solo los que entraron de fuera
			continue
		} else if err != nil {
			failIssueFile(w, err)
			return
		}
		for _, name := range x.Handles[:min(len(x.Handles), issueAssignMaxHandles)] {
			// La regla de asignar de siempre (rol, estar en la organización o haber participado), y solo cuentas.
			account, err := a.d.Q.AssigneeUser(r.Context(), strings.TrimPrefix(strings.TrimSpace(name), "@"))
			if err == nil {
				err = a.iss.Issues.CheckAssignees(r.Context(), cp, []string{account.Handle})
			}
			if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, issues.ErrAssignee) {
				if !slices.Contains(out.Left, name) {
					out.Left = append(out.Left, name)
				}
				continue
			} else if err != nil {
				failIssueFile(w, err)
				return
			}
			kind := "person"
			if account.Kind == "agent" {
				kind = "agent"
			}
			n, err := a.d.Q.AssignIssue(r.Context(), store.AssignIssueParams{IssueID: issue.ID, Name: account.Handle, Kind: kind, UserID: &account.ID, AssignedBy: u.Handle})
			if err != nil {
				failIssueFile(w, err)
				return
			}
			out.Assigned += int(n)
		}
	}
	if out.Assigned > 0 {
		a.au.Log(r.Context(), audit.Event{OrgID: &org.ID, Action: "project.issues.import.assignees", ResourceKind: "project", ResourceID: p.ID.String(),
			IP: c.ip, Detail: map[string]any{"import": id.String(), "asignados": out.Assigned}}.By(c.actor))
	}
	ok(w, out)
}
