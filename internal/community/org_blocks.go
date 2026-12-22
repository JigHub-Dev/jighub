package community

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/store"
)

// Bloqueo por organización (docs/COMUNIDAD-WEB.md, «Moderación de la instalación»). Quien es dueña de una organización bloquea a una
// cuenta para todos los proyectos de la organización: no comenta, no propone, no abre discusiones ni destaca. El bloqueo recae en la
// persona responsable (la raíz) y alcanza a todos sus agentes, como el de un proyecto. Lleva motivo y fecha, y los lee la persona.
// Quien tiene un rol en la organización o en el proyecto no queda fuera nunca (como con los límites), y por eso no se bloquea a un miembro.

// OrgBlock es un bloqueo de una organización.
type OrgBlock struct {
	OrgID  uuid.UUID
	UserID uuid.UUID // la persona responsable
	Handle string
	Name   string
	Kind   string
	Reason string
	By     string // @handle de quien lo puso
	At     time.Time
}

// BlockInOrg bloquea a la raíz de target en la organización. Quien llama ya comprobó que es una persona dueña de la organización. El
// motivo es obligatorio: la persona lo lee. Bloquear de nuevo reemplaza el motivo y la fecha.
func (s *Service) BlockInOrg(ctx context.Context, by store.User, org store.Organization, target store.User, reason string) error {
	if by.Kind == "agent" {
		return userError("los bloqueos los ponen personas")
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return userError("escribe el motivo: la persona lo va a leer")
	}
	if n := len([]rune(reason)); n > 500 {
		return userError("el motivo admite hasta 500 caracteres")
	}
	root := Root(target)
	if root == Root(by) {
		return ErrSelf
	}
	for _, id := range []uuid.UUID{root, target.ID} {
		member, err := s.q.IsOrgMember(ctx, store.IsOrgMemberParams{OrgID: org.ID, UserID: id})
		if err != nil {
			return err
		}
		if member {
			return userError("esa cuenta es miembro de la organización: quítala de sus miembros antes, o sanciónala en un proyecto")
		}
	}
	return s.q.BlockInOrg(ctx, store.BlockInOrgParams{OrgID: org.ID, UserID: root, Reason: reason, CreatedBy: &by.ID})
}

// UnblockInOrg quita el bloqueo de una persona (la raíz) en la organización.
func (s *Service) UnblockInOrg(ctx context.Context, by store.User, orgID, userID uuid.UUID) error {
	if by.Kind == "agent" {
		return userError("los bloqueos los quitan personas")
	}
	n, err := s.q.UnblockInOrg(ctx, store.UnblockInOrgParams{OrgID: orgID, UserID: userID})
	if err != nil {
		return err
	}
	if n == 0 {
		return userError("esa cuenta no estaba bloqueada en la organización")
	}
	return nil
}

// OrgBlocks son las cuentas bloqueadas en la organización, la más reciente primero.
func (s *Service) OrgBlocks(ctx context.Context, orgID uuid.UUID) ([]OrgBlock, error) {
	rows, err := s.q.ListOrgBlocks(ctx, orgID)
	if err != nil {
		return nil, err
	}
	out := make([]OrgBlock, len(rows))
	for i, r := range rows {
		out[i] = OrgBlock{OrgID: r.OrgID, UserID: r.UserID, Handle: r.Handle, Name: r.DisplayName, Kind: r.Kind, Reason: r.Reason, By: r.CreatedByHandle, At: r.CreatedAt.Time}
	}
	return out, nil
}

// OrgBlockOf dice si la organización bloqueó a esta cuenta (o a su responsable) y con qué motivo.
func (s *Service) OrgBlockOf(ctx context.Context, orgID uuid.UUID, u store.User) (OrgBlock, bool, error) {
	r, err := s.q.GetOrgBlockOf(ctx, store.GetOrgBlockOfParams{OrgID: orgID, Roots: []uuid.UUID{Root(u), u.ID}})
	if errors.Is(err, pgx.ErrNoRows) {
		return OrgBlock{}, false, nil
	}
	if err != nil {
		return OrgBlock{}, false, err
	}
	return OrgBlock{OrgID: r.OrgID, UserID: r.UserID, Reason: r.Reason, By: r.CreatedByHandle, At: r.CreatedAt.Time}, true, nil
}

// CheckOrgBlock frena lo que se hace sobre una propuesta propia (versión nueva, cerrarla, marcarla lista): no pasa por los límites ni
// por el interruptor, porque no es «proponer» de nuevo, pero un bloqueo de la organización sí lo frena, como el del proyecto. Quien
// tiene un rol en el proyecto no queda fuera.
func (s *Service) CheckOrgBlock(ctx context.Context, p store.Project, u store.User) error {
	if err := s.AgentReach(ctx, u, p.OrgID); err != nil {
		return err
	}
	if member, maintainer := s.accessOf(ctx, u, p); member || maintainer {
		return nil
	}
	return s.checkOrgBlock(ctx, p, u, ActPropose)
}

// checkOrgBlock frena la acción de una cuenta bloqueada en la organización del proyecto. El mensaje dice quién la bloqueó, desde cuándo y por qué.
func (s *Service) checkOrgBlock(ctx context.Context, p store.Project, u store.User, act Action) error {
	b, blocked, err := s.OrgBlockOf(ctx, p.OrgID, u)
	if err != nil || !blocked {
		return err
	}
	name := "la organización"
	if o, err := s.q.GetOrg(ctx, p.OrgID); err == nil {
		name = o.Name
	}
	who := "tu cuenta"
	if u.Kind == "agent" {
		who = "la persona que responde por tu cuenta"
	}
	return gateErr(CodeBlockedInOrg, fmt.Sprintf("No puedes %s en los proyectos de %s: quien la dirige bloqueó a %s %s. Motivo: %s", act.verb(), name, who, UntilText(b.At), b.Reason))
}
