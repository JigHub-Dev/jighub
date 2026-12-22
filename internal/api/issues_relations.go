package api

import (
	"context"
	"net/http"
	"strconv"

	"jighub/internal/conv"
	"jighub/internal/issues"
)

// Sub-issues y dependencias en la API de issues (docs/ISSUES.md, «Sub-issues y dependencias»). Todo es del mismo proyecto.
//
//	GET   .../issues            cada issue trae parent (número, 0 = sin padre), sub_issues_total, sub_issues_closed y blocked
//	GET   .../issues/{n}        además sub_issues, blocked_by y blocking: [{number, title, state, state_reason}]
//	PATCH .../issues/{n}        parent (número; 0 lo quita), sub_issues, blocked_by, blocking (listas de números que reemplazan
//	                            a las actuales). Piden project.land. Cerrar un padre con sub-issues abiertos responde `warnings`.

type refJSON struct {
	Number      int    `json:"number"`
	Title       string `json:"title"`
	State       string `json:"state"`
	StateReason string `json:"state_reason,omitempty"`
	HiddenText  bool   `json:"hidden_text,omitempty"` // el título lleva algo que la web no enseña
}

func refsView(rs []issues.Ref) *[]refJSON {
	out := make([]refJSON, 0, len(rs))
	for _, r := range rs {
		out = append(out, refJSON{Number: r.Number, Title: r.Title, HiddenText: hiddenLines(r.Title), State: r.State, StateReason: r.CloseReason})
	}
	return &out
}

// relationsInto completa la ficha con las listas de relaciones.
func (a *API) relationsInto(ctx context.Context, cp conv.Project, n int, j *issueJSON) error {
	rel, err := a.iss.Issues.Relations(ctx, cp, n)
	if err != nil {
		return err
	}
	j.SubIssues, j.BlockedBy, j.Blocking = refsView(rel.Children), refsView(rel.BlockedBy), refsView(rel.Blocking)
	j.Duplicates = refsView(rel.Duplicates)
	return nil
}

func (in issueIn) touchesRelations() bool {
	return in.Parent != nil || in.SubIssues != nil || in.BlockedBy != nil || in.Blocking != nil
}

// patchRelations aplica los campos de relaciones de un PATCH; false si ya respondió con un error.
func (a *API) patchRelations(w http.ResponseWriter, ctx context.Context, cp conv.Project, n int, actor conv.Actor, in issueIn) bool {
	svc := a.iss.Issues
	fail := func(err error) bool {
		if err != nil {
			a.failIssue(w, err)
			return false
		}
		return true
	}
	rel, err := svc.Relations(ctx, cp, n)
	if !fail(err) {
		return false
	}
	if in.Parent != nil {
		switch {
		case *in.Parent <= 0:
			if !fail(svc.ClearParent(ctx, cp, n, actor)) {
				return false
			}
		case rel.Parent == nil || rel.Parent.Number != *in.Parent:
			if !fail(svc.SetParent(ctx, cp, n, actor, *in.Parent)) {
				return false
			}
		}
	}
	if in.SubIssues != nil {
		want := toSet(*in.SubIssues)
		for _, c := range rel.Children {
			if !want[c.Number] && !fail(svc.ClearParentOf(ctx, cp, n, actor, c.Number)) {
				return false
			}
		}
		for _, c := range *in.SubIssues {
			if !fail(svc.SetParent(ctx, cp, c, actor, n)) {
				return false
			}
		}
	}
	if in.BlockedBy != nil {
		want := toSet(*in.BlockedBy)
		for _, b := range rel.BlockedBy {
			if !want[b.Number] && !fail(svc.RemoveBlocker(ctx, cp, n, actor, b.Number)) {
				return false
			}
		}
		for _, b := range *in.BlockedBy {
			if !fail(svc.AddBlocker(ctx, cp, n, actor, b)) {
				return false
			}
		}
	}
	if in.Blocking != nil {
		want := toSet(*in.Blocking)
		for _, b := range rel.Blocking {
			if !want[b.Number] && !fail(svc.RemoveBlocking(ctx, cp, n, actor, b.Number)) {
				return false
			}
		}
		for _, b := range *in.Blocking {
			if !fail(svc.AddBlocking(ctx, cp, n, actor, b)) {
				return false
			}
		}
	}
	return true
}

func toSet(ns []int) map[int]bool {
	m := make(map[int]bool, len(ns))
	for _, n := range ns {
		m[n] = true
	}
	return m
}

// openChildrenWarning es el aviso al cerrar un padre con sub-issues abiertos (cierra igual).
func (a *API) openChildrenWarning(ctx context.Context, cp conv.Project, n int) string {
	rel, err := a.iss.Issues.Relations(ctx, cp, n)
	if err != nil || rel.OpenChildren() == 0 {
		return ""
	}
	return "tiene " + strconv.Itoa(rel.OpenChildren()) + " sub-issues abiertos"
}
