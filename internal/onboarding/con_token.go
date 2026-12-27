package onboarding

import (
	"context"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Lo propio de crear con un token (la API, y con ella el MCP y `jh`): el permiso es `project.create`, publicar pide además
// `project.visibility` (lo mira publishWithToken) y el proyecto de un agente queda a nombre de quien responde por él.

// mayCreateWithToken es mayCreate para quien lleva un token.
func (s *Service) mayCreateWithToken(ctx context.Context, c accounts.Caller, org store.Organization) error {
	if authz.DiskFull() {
		return forbidden(authz.DiskFullMessage)
	}
	if s.Authz.Can(ctx, c.Actor, authz.ProjectCreate, authz.OrgRes(org.ID)) {
		return nil
	}
	_ = audit.Record(ctx, s.Q, audit.Event{OrgID: &org.ID, Action: audit.AccessDenied, ResourceKind: "org", ResourceID: org.Slug, Result: audit.Denied, IP: c.IP,
		Detail: map[string]any{"acción": string(authz.ProjectCreate)}}.By(c.Actor)) // idioma: no (solo con token: API, MCP y jh)
	if d, err := s.Authz.Decide(ctx, c.Actor, authz.ProjectCreate, authz.OrgRes(org.ID)); err == nil && d.Reason == authz.OwnersCreateProjectsReason {
		return forbidden("En " + org.Name + " solo sus dueños crean proyectos: pídeselo a uno. Un token no cambia esto.") // idioma: no (solo con token: API, MCP y jh)
	}
	return forbidden("Crear proyectos en " + org.Name + " pide el permiso «" + authz.ActionLabel(authz.ProjectCreate) + "» en el token, sin limitarlo a " + // idioma: no (solo con token: API, MCP y jh)
		"proyectos concretos, y que tú (o quien responde por el agente) seas mantenedor de la organización.") // idioma: no (solo con token: API, MCP y jh)
}

// publishWithToken mira que quien lleva un token pueda además publicar: el permiso concedido aparte sustituye a la
// confirmación de identidad que la web pide a la persona. Que pueda crear ahí lo mira quien llama. El proyecto del agente de
// una persona queda a nombre de ella; el de un agente de organización, de sus dueños: ahí quien emitió el token tiene que serlo.
func (s *Service) publishWithToken(ctx context.Context, c accounts.Caller, org store.Organization) error {
	may := c.Actor.Token.AllowsOrg(authz.ProjectVisibility, org.ID) // authz no lo pide solo: la organización pública no basta
	if may && !c.Actor.IsHuman() {
		u, err := s.Q.GetUser(ctx, c.Actor.ID)
		if err != nil {
			return err
		}
		if u.ResponsibleUserID == nil {
			may = false
			if who := c.Actor.Token.Issuer; who != nil {
				p, err := s.Q.GetUser(ctx, *who)
				if err != nil {
					return err
				}
				may = p.Kind != "agent" && s.Authz.Can(ctx, authz.ActorOf(p), authz.OrgSettings, authz.OrgRes(org.ID))
			}
		}
	}
	if may {
		return nil
	}
	_ = audit.Record(ctx, s.Q, audit.Event{OrgID: &org.ID, Action: audit.AccessDenied, ResourceKind: "org", ResourceID: org.Slug, Result: audit.Denied, IP: c.IP,
		Detail: map[string]any{"acción": string(authz.ProjectVisibility)}}.By(c.Actor)) // idioma: no (solo con token: API, MCP y jh)
	return forbidden("Publicar pide además el permiso «" + authz.ActionLabel(authz.ProjectVisibility) + "», que se marca al aprobar `jh` o al crear el token, " + // idioma: no (solo con token: API, MCP y jh)
		"y, si es un agente, que quien responde por él pueda publicarlo. Créalo privado o publícalo desde la web.") // idioma: no (solo con token: API, MCP y jh)
}

// Upload es la orden que sube un proyecto de jig a p, recién creado, y lo que hay que saber de ella, con la de quien viene de
// Git. Sin orden, note dice por qué no se puede.
func (s *Service) Upload(ctx context.Context, actor authz.Actor, p store.Project) (command, note string) {
	if s.Remote == "" {
		return "", "Esta instalación no recibe repositorios por red: eso lo abre quien la administra. Mientras, los archivos se suben con «jh escribir» (en MCP, write_files)." // idioma: no (solo con token: API, MCP y jh)
	}
	if need, err := accounts.ReviewRequired(ctx, s.Q, p.JigdProject); err != nil || need {
		return "", "Ahora no se puede subir un repositorio a este proyecto: exige revisión, y una subida de historia entra sin ella." // idioma: no (solo con token: API, MCP y jh)
	}
	note = "Esa orden solo mira qué subiría tu proyecto de jig. Para subirlo, repítela con --confirm ID en lugar de --dry-run, con el ID del informe. " + // idioma: no (solo con token: API, MCP y jh)
		"¿Vienes de Git? Dentro de la carpeta de tu repositorio, la orden es «" + UploadStep(s.Remote, p.JigdProject).Command + "»." // idioma: no (solo con token: API, MCP y jh)
	if actor.Token != nil && !s.Authz.Can(ctx, actor, authz.ProjectLand, authz.ProjectRes(p)) {
		note += " El token con el que lo creaste no puede subir (no incluye «" + authz.ActionLabel(authz.ProjectLand) + "»): súbelo con la sesión de jig login." // idioma: no (solo con token: API, MCP y jh)
	}
	return PushSteps(s.Remote, p.JigdProject)[0].Command, note
}
