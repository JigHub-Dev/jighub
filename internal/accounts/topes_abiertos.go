package accounts

// Topes de cosas abiertas a la vez (docs/diseno/COMUNIDAD.md §6.3): quien mantiene un proyecto dice cuántos issues y discusiones
// puede tener abiertos quien no es del proyecto, y quien dirige la organización, cuántos entre todos sus proyectos (valen los dos).
// Cuentan juntos la persona (u organización) que responde y sus agentes. Se miran
// en la transacción que crea o reabre, con el candado de la cuenta, así web, API y MCP responden igual. El de propuestas está en
// internal/proposals, con su cupo por reputación.

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// ReasonOpenCap es el Reason del *Error (KindConflict) de un tope de abiertos del proyecto; ReasonOrgOpenCap, del de toda la
// organización.
const (
	ReasonOpenCap    = "open_cap"
	ReasonOrgOpenCap = "org_open_cap"
)

var _ conv.OpenCapper = (*TextLimit)(nil)

// CheckOpen niega que by abra o reabra un issue o una discusión más en el proyecto si no es de él y ya tiene abiertos los que
// dejan el proyecto o su organización. Sin topes puestos, o para cualquier otra escritura, no hace nada.
func (l *TextLimit) CheckOpen(ctx context.Context, q store.Querier, project, by uuid.UUID, kind string) error {
	if conv.IsMoving(ctx) || project == uuid.Nil || (kind != conv.WriteIssue && kind != conv.WriteDiscussion) {
		return nil
	}
	most, err := l.openCaps(ctx, q, project, by, kind)
	if err != nil || (most.project <= 0 && most.org <= 0) {
		return err
	}
	if err := q.LockTextLimit(ctx, most.account); err != nil {
		return err
	}
	if most.project > 0 {
		n, err := openCount(ctx, q, project, most.account, kind)
		if err != nil {
			return err
		}
		if int(n) >= most.project {
			return &Error{Kind: KindConflict, Reason: ReasonOpenCap, Msg: openCapMessage(kind, false, most.project, int(n)), Tope: openTope(kind, most.project, n)}
		}
	}
	if most.org > 0 {
		n, err := orgOpenCount(ctx, q, most.orgID, most.account, kind)
		if err != nil {
			return err
		}
		if int(n) >= most.org {
			return &Error{Kind: KindConflict, Reason: ReasonOrgOpenCap, Msg: openCapMessage(kind, true, most.org, int(n)), Tope: openTope(kind, most.org, n)}
		}
	}
	return nil
}

func openTope(kind string, most int, have int64) *Tope {
	resource := "open_issues"
	if kind == conv.WriteDiscussion {
		resource = "open_discussions"
	}
	return &Tope{Resource: resource, Limit: int64(most), Used: have, How: "Cierra lo que ya tengas abierto o espera a que se resuelva."}
}

// openLimits son los topes de abiertos que le tocan a una cuenta en un proyecto (el suyo y el de toda su organización; 0:
// ninguno) y contra quién cuentan.
type openLimits struct {
	account, orgID uuid.UUID
	project, org   int
}

// openCaps son los topes de abiertos que le tocan a by. CheckOpen y OpenUsage (consumo.go) parten de aquí.
func (l *TextLimit) openCaps(ctx context.Context, q store.Querier, project, by uuid.UUID, kind string) (openLimits, error) {
	var out openLimits
	own, err := q.GetProjectOpenCaps(ctx, project)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return openLimits{}, err
	}
	if err == nil {
		out.project = int(own.OpenIssuesMax)
		if kind == conv.WriteDiscussion {
			out.project = int(own.OpenDiscussionsMax)
		}
	}
	org, err := q.GetOrgOpenCapsOfProject(ctx, project)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return openLimits{}, err
	}
	if err == nil {
		out.orgID, out.org = org.OrgID, int(org.OpenIssuesMax)
		if kind == conv.WriteDiscussion {
			out.org = int(org.OpenDiscussionsMax)
		}
	}
	if out.project <= 0 && out.org <= 0 {
		return openLimits{}, nil
	}
	account, limited, err := quotaSubject(ctx, q, by)
	if err != nil || !limited {
		return openLimits{}, err
	}
	u, err := q.GetUser(ctx, by)
	if err != nil {
		return openLimits{}, err
	}
	if l.HasRole != nil && l.HasRole(ctx, u, project) {
		return openLimits{}, nil
	}
	out.account = account
	return out, nil
}

func openCount(ctx context.Context, q store.Querier, project, account uuid.UUID, kind string) (int64, error) {
	if kind == conv.WriteIssue {
		return q.CountOpenIssuesOfResponsible(ctx, store.CountOpenIssuesOfResponsibleParams{ProjectID: project, Account: account})
	}
	return q.CountOpenDiscussionsOfResponsible(ctx, store.CountOpenDiscussionsOfResponsibleParams{ProjectID: project, Account: account})
}

func orgOpenCount(ctx context.Context, q store.Querier, org, account uuid.UUID, kind string) (int64, error) {
	if kind == conv.WriteIssue {
		return q.CountOrgOpenIssuesOfResponsible(ctx, store.CountOrgOpenIssuesOfResponsibleParams{OrgID: org, Account: account})
	}
	return q.CountOrgOpenDiscussionsOfResponsible(ctx, store.CountOrgOpenDiscussionsOfResponsibleParams{OrgID: org, Account: account})
}

// openCapMessage dice qué tope paró a quien choca, el del proyecto o el de su organización. No nombra a nadie ni cuenta nada de
// otras cuentas.
func openCapMessage(kind string, ofOrg bool, most, have int) string {
	one, many, gender := "issue abierto", "issues abiertos", "o"
	if kind == conv.WriteDiscussion {
		one, many, gender = "discusión abierta", "discusiones abiertas", "a"
	}
	noun := many
	if most == 1 {
		noun = one
	}
	who, where := "Quien mantiene este proyecto", ""
	if ofOrg {
		who, where = "La organización de este proyecto", ", entre todos sus proyectos,"
	}
	return fmt.Sprintf("%s deja hasta %d %s a la vez%s a quien no es del proyecto, contando l%ss de tus agentes, "+
		"y ya tienes %d. Cierra algun%s o espera a que se resuelvan.", who, most, noun, where, gender, have, gender)
}
