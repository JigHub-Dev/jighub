package proposals

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/autoria"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Quién puede «traer lo nuevo» y lo que se anota al hacerlo: lo comparten la web y la API (con ella el MCP y `jh`).

// ErrNoOrigin no distingue un original que no existe de uno que no se puede ver.
var ErrNoOrigin = &Error{Msg: "No hay un original a la vista del que traer: puede que este proyecto no sea un derivado, que el original se haya borrado " +
	"o que ya no lo puedas leer. Lo que ya tienes en tu copia se queda."}

// Refuse es una negativa que se le enseña tal cual a quien pide.
func Refuse(msg string) error { return &Error{Msg: msg} }

// MayProject dice si quien pide puede hacer act en p con los datos de ahora, mirado en la organización de p.
type MayProject func(ctx context.Context, act authz.Action, p store.Project) bool

var visibilityOpen = map[string]int{authz.VisPrivate: 0, authz.VisInternal: 1, authz.VisPublic: 2}

// Pullable dice si del original o puede pasar contenido al derivado p: de una organización a otra solo lo público, y nunca a un
// derivado más visible que él.
func Pullable(p, o store.Project) bool {
	if o.OrgID != p.OrgID && o.Visibility != authz.VisPublic {
		return false
	}
	return visibilityOpen[p.Visibility] <= visibilityOpen[o.Visibility]
}

// PullOrigin es el original del que quien pide puede traer a p; si no, nil, sin distinguir por qué.
func (s *Service) PullOrigin(ctx context.Context, p store.Project, may MayProject) (*store.Project, *store.Organization) {
	if s.community == nil {
		return nil, nil
	}
	o, org, err := s.community.Origin(ctx, p)
	if err != nil || o == nil || !may(ctx, authz.ProjectRead, *o) || !Pullable(p, *o) {
		return nil, nil
	}
	return o, org
}

// PullStill vuelve a mirar, justo antes de entrar, el derivado y el original tal como estén entonces.
func (s *Service) PullStill(ctx context.Context, derivedID, originID, by uuid.UUID, may MayProject) error {
	u, err := s.q.GetUser(ctx, by)
	if err != nil {
		return err
	}
	p, err := s.q.GetProjectByID(ctx, derivedID)
	if err != nil {
		return err
	}
	switch {
	case p.JigdDoubtMs != nil:
		return Refuse("Primero hay que decidir si el proyecto que tiene jig es este mismo. No entró nada.")
	case p.ArchivedAt.Valid:
		return Refuse("El proyecto se archivó y es de solo lectura. No entró nada.")
	case !may(ctx, authz.ProjectLand, p):
		return Refuse("Ya no tienes permiso para escribir en este proyecto. No entró nada.")
	}
	if s.community != nil {
		if blocked, err := s.community.BlockedInProject(ctx, p.ID, u); err != nil || blocked || s.community.CheckOrgBlock(ctx, p, u) != nil {
			return Refuse("Quien mantiene este proyecto limitó tu participación. No entró nada.")
		}
	}
	o, _ := s.PullOrigin(ctx, p, may)
	if o == nil || o.ID != originID || o.JigdDoubtMs != nil {
		return ErrNoOrigin
	}
	if authz.DiskFull() {
		return Refuse(authz.DiskFullMessage)
	}
	return nil
}

// PullHistory es lo que queda en el historial de jig del derivado. Lo lee quien lee ese proyecto, vea o no el original, y no se
// reescribe (D118): el nombre y el rango solo se escriben de un original público.
func PullHistory(o store.Project, name string, from, to uint64) (motive, notes string) {
	if o.Visibility != authz.VisPublic || o.JigdDoubtMs != nil {
		return "Trae lo nuevo del original", ""
	}
	return fmt.Sprintf("Trae @%d..@%d de %s", from, to, name), fmt.Sprintf("Lo nuevo de [%s](/%s) entre @%d y @%d.", name, name, from, to)
}

// PullOrder es quién trae, qué tramo y lo que solo sabe quien llama.
type PullOrder struct {
	By           store.User
	Actor        authz.Actor // la misma cuenta, con su token si lo trae
	Agent, Human string      // quién firma en jig
	From, To     uint64
	WithConfig   bool
	AllowSecrets []string // rutas confirmadas en el aviso de claves
	IP           string
	Allowed      func(context.Context) error
	Hold         func(ctx context.Context, bytes int64) (func(entered bool), error)
}

// BringUpstream entra lo nuevo del original con su motivo, su auditoría y su autoría. originName es org/proyecto del original.
func (s *Service) BringUpstream(ctx context.Context, derived, origin store.Project, originName string, in PullOrder) (Pulled, error) {
	motive, notes := PullHistory(origin, originName, in.From, in.To)
	ctx = jigd.WithIdentity(ctx, jigd.Identity{Handle: in.By.Handle})
	out, err := s.ApplyPull(ctx, derived, origin, PullRequest{From: in.From, To: in.To, Agent: in.Agent, Human: in.Human,
		Motive: motive, Notes: notes, Allowed: in.Allowed, AllowSecrets: in.AllowSecrets, WithConfig: in.WithConfig, Hold: in.Hold})
	if err != nil {
		return out, err
	}
	detail := map[string]any{"origin": origin.ID.String(), "desde": in.From, "hasta": in.To, "tx": out.Tx, "aprobacion": out.Approval, "excluidos": out.Excluded, "con_jig": in.WithConfig}
	out.Confirmed.Audit(detail)
	audit.New(s.q).Log(context.WithoutCancel(ctx), audit.Event{OrgID: &derived.OrgID, Action: "project.pull_upstream", ResourceKind: "project", ResourceID: derived.ID.String(),
		Detail: detail, IP: in.IP}.By(in.Actor))
	if !out.Nothing && out.Approval == "" {
		// El cambio ya está en el tronco: un fallo aquí no lo deshace.
		if err := autoria.Registrar(context.WithoutCancel(ctx), s.q, derived.ID, out.Tx, in.By.ID, in.By.ID); err != nil {
			slog.Error("no se pudo registrar la autoría", "tx", out.Tx, "error", err)
		}
	}
	return out, nil
}
