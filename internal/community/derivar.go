package community

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/hechos"
	"jighub/internal/idioma"
	"jighub/internal/quota"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Lo que comparten la web y la API (con ella el MCP y `jh`) al derivar.

// DeriveAction es lo que hay que poder en el original para derivarlo: leerlo si es público y, si no, escribir en él.
func DeriveAction(origin store.Project) authz.Action {
	if origin.Visibility == authz.VisPublic {
		return authz.ProjectRead
	}
	return authz.ProjectLand
}

// ErrCopyTurn: quien deriva ya tiene una copia en marcha.
var ErrCopyTurn = idioma.NuevoError(textos.ComunidadDominioCopiaEnMarcha)

// ForkHooks es lo que derivar pide a otros servicios. Las dos pueden ser nil.
type ForkHooks struct {
	// Explain dice por qué no cabe en el dueño del destino.
	Explain func(ctx context.Context, org, viewer uuid.UUID, need int64) string
	// Confirm confirma en jig que el proyecto nuevo nace cerrado.
	Confirm func(ctx context.Context, jigdProject string)
}

// ForkNow es Fork con turno, el rechazo de cuota que se le enseña a quien lo pide y la auditoría. by es la cuenta que deriva y
// actor, la misma con su token si lo trae. Quien llama ya comprobó los permisos en el origen y en el destino.
func (s *Service) ForkNow(dest context.Context, jc Copier, by store.User, actor authz.Actor, in DeriveInput, noNotes bool, ip string, h ForkHooks) (store.Project, error) {
	release, ok := s.CopySlot(by.ID)
	if !ok {
		return store.Project{}, ErrCopyTurn
	}
	defer release()
	// jig copia el proyecto con su historia, notas, enlaces y manifiestos (P6). Nace privado y sin verificar.
	p, err := s.Fork(dest, jc, in, noNotes, by.Handle)
	var full *quota.Exceeded
	if errors.As(err, &full) {
		qe := accounts.AsQuotaError(full)
		accounts.QuotaRejected(dest, s.q, qe, audit.Event{IP: ip}.By(actor))
		var ae *accounts.Error
		if full.Resource == quota.StorageMB && errors.As(qe, &ae) && h.Explain != nil {
			if why := h.Explain(dest, in.Target.ID, by.ID, int64(full.Add)<<20); why != "" {
				ae.Msg = why
			}
		}
		return p, qe
	}
	if err != nil {
		return p, err
	}
	if h.Confirm != nil {
		h.Confirm(dest, p.JigdProject) // nace privado: si jig lo confirma ya, no se avisa de nada
	}
	audit.New(s.q).Log(context.WithoutCancel(dest), audit.Event{OrgID: &in.Target.ID, Action: "project.derive", ResourceKind: "project", ResourceID: p.ID.String(),
		Detail: map[string]any{"origin": in.Origin.ID.String(), "tx": in.OriginTx}, IP: ip}.By(actor))
	hechos.Anotar(dest, s.q, p, hechos.Forked, actor, nil) // sin nombrar el original: puede no verlo quien ve la copia
	s.avisarDerivado(dest, in.Origin, p, actor)
	return p, nil
}

// avisarDerivado cuenta a los webhooks del original que lo derivaron en made. Si la copia se puede contar lo decide la salida
// (webhooks.Bridge): de una que no es pública no sale nada.
func (s *Service) avisarDerivado(ctx context.Context, origin, made store.Project, by authz.Actor) {
	ctx, cancel := context.WithTimeout(rls.WithOrg(context.WithoutCancel(ctx), origin.OrgID), 30*time.Second)
	defer cancel()
	hechos.Sacar(ctx, s.q, origin, hechos.Derived, by, map[string]any{"copy": made.ID, "copy_org": made.OrgID})
}

// ownDerived deja el derivado a quien lo pidió, si todavía puede crear en el destino. El de un agente queda a nombre de quien
// responde por él (dueña), y el agente como contribuidor: igual que al crear un proyecto.
func ownDerived(ctx context.Context, q *store.Queries, org uuid.UUID, p store.Project, by *uuid.UUID) error {
	if by == nil {
		return nil
	}
	u, err := q.GetUser(ctx, *by)
	if err != nil {
		return err
	}
	az := authz.New(q)
	if u.Kind != "agent" {
		if !az.Can(ctx, authz.ActorOf(u), authz.OrgProjectCreate, authz.OrgRes(org)) {
			return nil
		}
		return q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org, ProjectID: p.ID, UserID: by, Role: string(authz.RoleOwner), CreatedBy: by})
	}
	if u.ResponsibleUserID != nil {
		responsible, err := q.GetUser(ctx, *u.ResponsibleUserID)
		if err != nil {
			return err
		}
		if !az.Can(ctx, authz.ActorOf(responsible), authz.ProjectCreate, authz.OrgRes(org)) {
			return nil
		}
	}
	p.CreatedBy = by
	return accounts.GrantAgentProject(ctx, q, authz.ActorOf(u), p)
}
