package community

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/accounts"
	"jighub/internal/db"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Bloqueo por organización (docs/COMUNIDAD-WEB.md, «Moderación de la instalación»). Quien es dueña de una organización bloquea a una
// cuenta para todos los proyectos de la organización: no comenta, no propone, no abre discusiones ni destaca. El bloqueo recae en la
// persona responsable (la raíz) y alcanza a todos sus agentes, como el de un proyecto. Lleva motivo y fecha, y los lee la persona.
// El bloqueo es un veto: quien lo recibe pierde ahí los roles en proyectos que tuviera, como persona de fuera, y no recibe ninguno
// mientras dure (la base lo niega). A un miembro se le veta desde los miembros o los equipos (accounts.VetoMember).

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
	Until  *time.Time // nil: hasta que alguien lo quite
}

// OrgBlockDays son las duraciones que se ofrecen al bloquear en una organización; 0 es hasta que alguien lo quite.
var OrgBlockDays = []int{0, 1, 3, 7, 30}

// BlockInOrg bloquea a la raíz de target en la organización. Quien llama ya comprobó que es una persona dueña de la organización. El
// motivo es obligatorio: la persona lo lee. Bloquear de nuevo reemplaza el motivo y la fecha.
func (s *Service) BlockInOrg(ctx context.Context, by store.User, org store.Organization, target store.User, reason string) error {
	return s.BlockInOrgFor(ctx, by, org, target, reason, 0)
}

// BlockInOrgFor es BlockInOrg por days días (uno de OrgBlockDays). Los roles que el veto quitó no vuelven al vencer.
func (s *Service) BlockInOrgFor(ctx context.Context, by store.User, org store.Organization, target store.User, reason string, days int) error {
	if !slices.Contains(OrgBlockDays, days) {
		return userError{textos.ComunidadDominioBloqueoDura}
	}
	var until *time.Time
	if days > 0 {
		t := time.Now().Add(time.Duration(days) * 24 * time.Hour)
		until = &t
	}
	if by.Kind == "agent" {
		return userError{textos.ComunidadDominioBloqueosPonen}
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return userError{textos.ComunidadDominioBloqueoMotivo}
	}
	if n := len([]rune(reason)); n > 500 {
		return userError{textos.ComunidadDominioMotivoMax500}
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
			return userError{textos.ComunidadDominioBloqueoMiembro}
		}
	}
	// El veto y el corte de lo que ya tenía, las dos cosas o ninguna.
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT set_config('jighub.org_id', $1, true)", org.ID.String()); err != nil {
		return err
	}
	in, end := db.WithTx(ctx, tx)
	defer end()
	q := store.New(tx)
	if err := accounts.LockAccess(in, q, []uuid.UUID{org.ID}, nil, root); err != nil {
		return err
	}
	if err := q.BlockInOrg(in, store.BlockInOrgParams{OrgID: org.ID, UserID: root, Reason: reason, CreatedBy: &by.ID, ExpiresAt: pgNullTime(until)}); err != nil {
		return err
	}
	runners, err := accounts.CutVetoed(in, q, org, root, by.ID)
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	if s.Revoked != nil {
		s.Revoked(context.WithoutCancel(ctx), runners, "veto en la organización") // idioma: no
	}
	return nil
}

// UnblockInOrg quita el bloqueo de una persona (la raíz) en la organización.
func (s *Service) UnblockInOrg(ctx context.Context, by store.User, orgID, userID uuid.UUID) error {
	if by.Kind == "agent" {
		return userError{textos.ComunidadDominioBloqueosQuitan}
	}
	n, err := s.q.UnblockInOrg(ctx, store.UnblockInOrgParams{OrgID: orgID, UserID: userID})
	if err != nil {
		return err
	}
	if n == 0 {
		return userError{textos.ComunidadDominioBloqueoNoEstaba}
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
		out[i] = OrgBlock{OrgID: r.OrgID, UserID: r.UserID, Handle: r.Handle, Name: r.DisplayName, Kind: r.Kind, Reason: r.Reason, By: r.CreatedByHandle, At: r.CreatedAt.Time,
			Until: timeOrNil(r.ExpiresAt)}
	}
	return out, nil
}

// OrgBlockOf dice si la organización bloqueó a esta cuenta (o a su responsable, o a otro agente de su organización de
// fuera) y con qué motivo.
func (s *Service) OrgBlockOf(ctx context.Context, orgID uuid.UUID, u store.User) (OrgBlock, bool, error) {
	roots := []uuid.UUID{Root(u), u.ID}
	if orgAgent(u) {
		siblings, err := s.siblingAgents(ctx, orgID, *u.ResponsibleOrgID)
		if err != nil {
			return OrgBlock{}, false, err
		}
		roots = append(roots, siblings...)
	}
	r, err := s.q.GetOrgBlockOf(ctx, store.GetOrgBlockOfParams{OrgID: orgID, Roots: roots})
	if errors.Is(err, pgx.ErrNoRows) {
		return OrgBlock{}, false, nil
	}
	if err != nil {
		return OrgBlock{}, false, err
	}
	return OrgBlock{OrgID: r.OrgID, UserID: r.UserID, Reason: r.Reason, By: r.CreatedByHandle, At: r.CreatedAt.Time, Until: timeOrNil(r.ExpiresAt)}, true, nil
}

func timeOrNil(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	return &t.Time
}

// LiftedOrgBlock es un bloqueo temporal que acaba de vencer.
type LiftedOrgBlock struct{ OrgID, UserID uuid.UUID }

// LiftExpiredOrgBlocks borra los bloqueos de organización que vencieron y los devuelve. Lo llama la tarea de lo que caduca.
func (s *Service) LiftExpiredOrgBlocks(ctx context.Context) ([]LiftedOrgBlock, error) {
	rows, err := s.q.DeleteExpiredOrgBlocks(rls.Maintenance(ctx, "quitar los bloqueos temporales vencidos de todas las organizaciones")) // idioma: no
	if err != nil {
		return nil, err
	}
	out := make([]LiftedOrgBlock, len(rows))
	for i, r := range rows {
		out[i] = LiftedOrgBlock{OrgID: r.OrgID, UserID: r.UserID}
	}
	return out, nil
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

// orgBlockEnd dice hasta cuándo dura, si tiene fin.
func orgBlockEnd(ctx context.Context, until *time.Time) string {
	if until == nil {
		return ""
	}
	return textos.ComunidadDominioOrgBloqueoHasta.T(ctx, until.UTC().Format("2006-01-02 15:04"))
}

// checkOrgBlock frena la acción de una cuenta bloqueada en la organización del proyecto. El mensaje dice quién la bloqueó, desde cuándo y por qué.
func (s *Service) checkOrgBlock(ctx context.Context, p store.Project, u store.User, act Action) error {
	b, blocked, err := s.OrgBlockOf(ctx, p.OrgID, u)
	if err != nil || !blocked {
		return err
	}
	orgName := ""
	if o, err := s.q.GetOrg(ctx, p.OrgID); err == nil {
		orgName = o.Name
	}
	who := textos.ComunidadDominioTuCuenta
	if u.Kind == "agent" {
		who = textos.ComunidadDominioTuResponsable
	}
	if orgAgent(u) {
		who = textos.ComunidadDominioTuAgente
	}
	return gateData(CodeBlockedInOrg, func(ctx context.Context) string {
		name := orgName
		if name == "" {
			name = textos.ComunidadDominioLaOrganizacion.T(ctx)
		}
		when := textos.ComunidadDominioOrgBloqueoCuando.T(ctx, who.T(ctx), UntilTextIn(ctx, b.At))
		return textos.ComunidadDominioOrgBloqueoFrena.T(ctx, act.verbIn(ctx), name, when) +
			textos.ComunidadDominioOrgBloqueoMotivo.T(ctx, b.Reason) + orgBlockEnd(ctx, b.Until)
	})
}
