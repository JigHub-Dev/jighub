package mcpsrv

// list_org_environments: qué hay en cada entorno de los proyectos de una organización.

import (
	"context"
	"strconv"
	"time"
)

type orgEnvironmentsInput struct {
	Org    string `json:"org" jsonschema:"identificador de la organización"`
	Cursor string `json:"cursor,omitempty" jsonschema:"cursor de la respuesta anterior"`
	textInput
}

func (s *session) listOrgEnvironments(ctx context.Context, in orgEnvironmentsInput) (string, error) {
	org, err := segment(in.Org, "org")
	if err != nil {
		return "", err
	}
	var pg page[struct {
		Project          string    `json:"project"`
		Environment      string    `json:"environment"`
		Tx               uint64    `json:"tx"`
		DeployedBy       string    `json:"deployed_by"`
		DeployedAt       time.Time `json:"deployed_at"`
		AwaitingApproval int       `json:"awaiting_approval"`
		RunningTx        uint64    `json:"running_tx"`
		TrunkTip         uint64    `json:"trunk_tip"`
		Locked           bool      `json:"locked"`
		LockReason       string    `json:"lock_reason"`
	}]
	if err := s.get(ctx, withCursor("/api/v1/orgs/"+org+"/environments", in.Cursor), &pg); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(pg.Data) == 0 {
		t.line("No hay entornos que puedas ver en esa organización.")
		return t.finish(), nil
	}
	for _, e := range pg.Data {
		l := t.inline(e.Project, 120) + " · " + t.inline(e.Environment, 60) + ": "
		if e.Tx == 0 {
			l += "nada todavía"
		} else {
			since := ""
			if !e.DeployedAt.IsZero() {
				since = ", " + e.DeployedAt.UTC().Format(time.DateOnly)
			}
			l += "@" + strconv.FormatUint(e.Tx, 10) + " (" + t.inline(e.DeployedBy, 80) + since + ")"
		}
		if e.TrunkTip > e.Tx {
			l += ", la punta va en @" + strconv.FormatUint(e.TrunkTip, 10)
		}
		if e.RunningTx > 0 {
			l += ", en curso @" + strconv.FormatUint(e.RunningTx, 10)
		}
		if e.AwaitingApproval > 0 {
			l += ", " + strconv.Itoa(e.AwaitingApproval) + " esperan visto bueno"
		}
		if e.Locked {
			l += ", BLOQUEADO: " + t.inline(e.LockReason, 500)
		}
		t.line("%s", l)
	}
	pg.more(t)
	return t.finish(), nil
}
