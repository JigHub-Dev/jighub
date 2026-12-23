package onboarding

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Lo propio de crear con un token (la API, y con ella el MCP y `jh`): el permiso es `project.create`, el proyecto no se publica
// y el de un agente queda a nombre de quien responde por él.

// PublishNeedsWeb es lo que se le dice a quien pide nacer público con un token.
const PublishNeedsWeb = "Publicar pide confirmar tu identidad en la web: créalo privado y publícalo después desde sus ajustes."

// mayCreateWithToken es mayCreate para quien lleva un token.
func (s *Service) mayCreateWithToken(ctx context.Context, c accounts.Caller, org store.Organization) error {
	if authz.DiskFull() {
		return forbidden(authz.DiskFullMessage)
	}
	if s.Authz.Can(ctx, c.Actor, authz.ProjectCreate, authz.OrgRes(org.ID)) {
		return nil
	}
	_ = audit.Record(ctx, s.Q, audit.Event{OrgID: &org.ID, Action: audit.AccessDenied, ResourceKind: "org", ResourceID: org.Slug, Result: audit.Denied, IP: c.IP,
		Detail: map[string]any{"acción": string(authz.ProjectCreate)}}.By(c.Actor))
	return forbidden("Crear proyectos en " + org.Name + " pide el permiso «" + authz.ActionLabel(authz.ProjectCreate) + "» en el token, sin limitarlo a " +
		"proyectos concretos, y que tú (o quien responde por el agente) seas mantenedor de la organización.")
}

// privateForTokens deja en privado lo que no dice visibilidad (no vale la que la organización propone en el formulario) y rechaza
// publicar: la web pide confirmar identidad, y un token no puede.
func privateForTokens(visibility *string) error {
	switch *visibility {
	case "":
		*visibility = authz.VisPrivate
	case authz.VisPublic:
		return forbidden(PublishNeedsWeb)
	}
	return nil
}

// grantAgentProject da el proyecto recién creado por un agente a quien responde por él (dueña) y al agente lo justo para subirle
// su historia; el de un agente de organización ya es de los dueños de ella. A las personas ya las hizo dueñas register.
func grantAgentProject(ctx context.Context, q *store.Queries, actor authz.Actor, p store.Project) error {
	// Sin CreatedBy, a quien lo pidió lo sacaron mientras se escribía: queda sin roles propios.
	if actor.IsHuman() || p.CreatedBy == nil || *p.CreatedBy != actor.ID {
		return nil
	}
	u, err := q.GetUser(ctx, actor.ID)
	if err != nil {
		return err
	}
	grant := func(user uuid.UUID, role authz.Role) error {
		return q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: p.OrgID, ProjectID: p.ID, UserID: &user, Role: string(role), CreatedBy: &actor.ID})
	}
	if u.ResponsibleUserID != nil {
		if err := grant(*u.ResponsibleUserID, authz.RoleOwner); err != nil {
			return err
		}
	}
	return grant(actor.ID, authz.RoleContributor)
}

// Upload es la orden que sube el repositorio de una carpeta a p, recién creado, y lo que hay que saber de ella. Sin orden, note
// dice por qué no se puede.
func (s *Service) Upload(ctx context.Context, actor authz.Actor, p store.Project) (command, note string) {
	if s.Remote == "" {
		return "", "Esta instalación no recibe repositorios por red."
	}
	if need, err := accounts.ReviewRequired(ctx, s.Q, p.JigdProject); err != nil || need {
		return "", "Ahora no se puede subir un repositorio a este proyecto: exige revisión, y una subida de historia entra sin ella."
	}
	step := UploadStep(s.Remote, p.JigdProject)
	note = step.Note
	if actor.Token != nil && !s.Authz.Can(ctx, actor, authz.ProjectLand, authz.ProjectRes(p)) {
		note += " El token con el que lo creaste no puede subir (no incluye «" + authz.ActionLabel(authz.ProjectLand) + "»): súbelo con la sesión de jig login."
	}
	return step.Command, note
}
