package oauthsrv

// Instalar una aplicación del directorio en una cuenta o en una organización. Instalar no da acceso a nadie: pone un techo a
// lo que la aplicación toca (proyectos y, en una organización, permisos). Cada persona la autoriza con su cuenta, como
// siempre. Ver docs/diseno/directorio-aplicaciones.md.

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/notify"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// InstallInput es lo que se eligió al instalar.
type InstallInput struct {
	ClientID string
	Revision int       // la de la ficha que se leyó: si ya es otra, no se instala
	Org      uuid.UUID // uuid.Nil: en la cuenta de quien instala
	All      bool      // todos los proyectos (de la organización, o a los que la persona tiene acceso)
	Projects []uuid.UUID
}

const maxInstallProjects = 200

func (s *Service) person(c accounts.Caller) error {
	if c.Actor.IsAnonymous() || !c.Actor.IsHuman() || c.Actor.Token != nil || c.Actor.Disabled {
		return &accounts.Error{Kind: accounts.KindForbidden, Msg: "Solo una persona con sesión instala o quita aplicaciones."}
	}
	return nil
}

// Install instala una aplicación publicada. En una organización solo lo hace una dueña, y la deja aprobada.
func (s *Service) Install(ctx context.Context, c accounts.Caller, in InstallInput) error {
	if err := s.person(c); err != nil {
		return err
	}
	if in.Org != uuid.Nil {
		if err := s.authorizeOwner(ctx, c, Owner{OrgID: in.Org}); err != nil {
			return err
		}
	}
	card, err := s.Card(ctx, in.ClientID) // solo lo publicado se instala
	if err != nil {
		return err
	}
	if in.Revision != card.Revision {
		return bad("La aplicación cambió desde que abriste esta pantalla. Mira otra vez lo que podrá hacer y vuelve a instalarla.")
	}
	app, err := s.q.GetOAuthApp(ctx, card.AppID)
	if err != nil {
		return notFound()
	}
	var projects []uuid.UUID // nil: todos
	if !in.All {
		if len(in.Projects) == 0 {
			return bad("Elige al menos un proyecto, o marca «Todos».")
		}
		if len(in.Projects) > maxInstallProjects {
			return bad("Son demasiados proyectos sueltos: marca «Todos».")
		}
		seen := map[uuid.UUID]bool{}
		for _, id := range in.Projects {
			if seen[id] {
				continue
			}
			seen[id] = true
			p, err := s.q.GetProjectByID(ctx, id)
			if err != nil || !s.az.Can(ctx, c.Actor, authz.ProjectRead, authz.ProjectRes(p)) || in.Org != uuid.Nil && p.OrgID != in.Org {
				return bad("Uno de los proyectos elegidos no existe, no es de la organización o no tienes acceso a él.")
			}
			if in.Org == uuid.Nil {
				blocked, err := s.orgBlocks(ctx, p.OrgID, app)
				if err != nil {
					return err
				}
				if blocked {
					return bad("Uno de los proyectos es de una organización donde una dueña tiene que aprobar esta aplicación. Pídelo desde la ficha, en «Pedir aprobación».")
				}
			}
			projects = append(projects, id)
		}
	}
	detail := map[string]any{"aplicación": app.Name, "cliente": app.ClientID, "alcances": card.Scopes, "proyectos": len(projects), "todos": in.All}
	return s.txDir(ctx, func(ctx context.Context, q *store.Queries) error {
		j := s.raw()
		ev := audit.Event{Action: audit.AppInstalled, ResourceKind: "oauth_app", ResourceID: app.ID.String(), IP: c.IP, Detail: detail}
		if in.Org == uuid.Nil {
			if _, err := j.Exec(ctx, `INSERT INTO app_installations (app_id, user_id, scopes, project_ids, installed_by) VALUES ($1, $2, $3, $4, $2)
				ON CONFLICT (user_id, app_id) WHERE user_id IS NOT NULL DO UPDATE SET scopes = EXCLUDED.scopes, project_ids = EXCLUDED.project_ids,
					updated_at = now()`, app.ID, c.Actor.ID, card.Scopes, projects); err != nil {
				return err
			}
			return audit.Write(ctx, q, ev.By(c.Actor))
		}
		org := in.Org
		if _, err := j.Exec(ctx, `INSERT INTO app_installations (app_id, org_id, scopes, project_ids, installed_by) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (org_id, app_id) WHERE org_id IS NOT NULL DO UPDATE SET scopes = EXCLUDED.scopes, project_ids = EXCLUDED.project_ids,
				installed_by = EXCLUDED.installed_by, updated_at = now(), removed_at = NULL`, app.ID, org, card.Scopes, projects, c.Actor.ID); err != nil {
			return err
		}
		if app.OwnerOrgID == nil || *app.OwnerOrgID != org {
			if err := q.ApproveOAuthOrgApp(ctx, store.ApproveOAuthOrgAppParams{OrgID: org, AppID: app.ID, ApprovedBy: &c.Actor.ID, AppName: app.Name, ClientID: app.ClientID, Scopes: card.Scopes}); err != nil {
				return err
			}
		}
		if _, err := q.DeleteOAuthOrgRequests(ctx, store.DeleteOAuthOrgRequestsParams{OrgID: org, AppID: app.ID}); err != nil {
			return err
		}
		if err := q.CloseAppRequestNotices(ctx, notify.AppRequestSubject(org, app.ID)); err != nil {
			return err
		}
		ev.OrgID = &org
		return audit.Write(ctx, q, ev.By(c.Actor))
	})
}

// Uninstall quita una aplicación de la cuenta: la instalación y todo acceso que la persona le hubiera dado.
func (s *Service) Uninstall(ctx context.Context, c accounts.Caller, appID uuid.UUID) error {
	if err := s.person(c); err != nil {
		return err
	}
	app, err := s.q.GetOAuthApp(ctx, appID)
	if err != nil || app.Builtin { // las máquinas de jig se cierran en «Máquinas»
		return notFound()
	}
	return s.txDir(ctx, func(ctx context.Context, q *store.Queries) error {
		j := s.raw()
		// Los códigos primero, como cortar.sql: borrarlos espera al canje en marcha y lo que sigue ve su autorización.
		if _, err := j.Exec(ctx, `DELETE FROM oauth_codes WHERE app_id = $1 AND user_id = $2`, appID, c.Actor.ID); err != nil {
			return err
		}
		if _, err := j.Exec(ctx, `DELETE FROM device_codes WHERE app_id = $1 AND decided_by = $2`, appID, c.Actor.ID); err != nil {
			return err
		}
		del, err := j.Exec(ctx, `DELETE FROM app_installations WHERE app_id = $1 AND user_id = $2`, appID, c.Actor.ID)
		if err != nil {
			return err
		}
		grants, err := j.Exec(ctx, `WITH en_orden AS (SELECT id FROM oauth_grants WHERE app_id = $1 AND user_id = $2 AND revoked_at IS NULL ORDER BY id FOR NO KEY UPDATE)
			UPDATE oauth_grants g SET revoked_at = now(), revoked_by = $2, revoked_reason = 'quitada por la persona' FROM en_orden WHERE g.id = en_orden.id`,
			appID, c.Actor.ID)
		if err != nil {
			return err
		}
		if del.RowsAffected() == 0 && grants.RowsAffected() == 0 {
			return &accounts.Error{Kind: accounts.KindNotFound, Msg: "Esa aplicación ya no está instalada."}
		}
		if _, err := j.Exec(ctx, `UPDATE oauth_tokens SET revoked_at = now()
			WHERE grant_id IN (SELECT id FROM oauth_grants WHERE app_id = $1 AND user_id = $2) AND revoked_at IS NULL`, appID, c.Actor.ID); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{Action: audit.AppUninstalled, ResourceKind: "oauth_app", ResourceID: appID.String(), IP: c.IP,
			Detail: map[string]any{"aplicación": app.Name, "cliente": app.ClientID}}.By(c.Actor))
	})
}

// UninstallOrg quita una aplicación de una organización: deja de tocar lo suyo al instante, la haya autorizado quien sea,
// hasta que una dueña la instale o la apruebe otra vez.
func (s *Service) UninstallOrg(ctx context.Context, c accounts.Caller, org, appID uuid.UUID) error {
	if err := s.authorizeOwner(ctx, c, Owner{OrgID: org}); err != nil {
		return err
	}
	app, err := s.q.GetOAuthApp(ctx, appID)
	if err != nil || app.Builtin {
		return notFound()
	}
	return s.txDir(ctx, func(ctx context.Context, q *store.Queries) error {
		if _, err := s.raw().Exec(ctx, `INSERT INTO app_installations (app_id, org_id, scopes, installed_by, removed_at) VALUES ($1, $2, $3, $4, now())
			ON CONFLICT (org_id, app_id) WHERE org_id IS NOT NULL DO UPDATE SET removed_at = now(), updated_at = now()`, appID, org, app.Scopes, c.Actor.ID); err != nil {
			return err
		}
		if _, err := q.UnapproveOAuthOrgApp(ctx, store.UnapproveOAuthOrgAppParams{OrgID: org, AppID: appID}); err != nil {
			return err
		}
		if _, err := q.DeleteOAuthOrgRequests(ctx, store.DeleteOAuthOrgRequestsParams{OrgID: org, AppID: appID}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &org, Action: audit.AppUninstalled, ResourceKind: "oauth_app", ResourceID: appID.String(), IP: c.IP,
			Detail: map[string]any{"aplicación": app.Name, "cliente": app.ClientID}}.By(c.Actor))
	})
}

// removedFromOrg dice si una dueña quitó la aplicación de la organización.
func (s *Service) removedFromOrg(ctx context.Context, org, app uuid.UUID) (bool, error) {
	var removed bool
	err := s.raw().QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM app_installations WHERE org_id = $1 AND app_id = $2 AND removed_at IS NOT NULL)`, org, app).Scan(&removed)
	return removed, err
}

// ceilings es lo que las instalaciones acotan de una aplicación cuando actúa por una persona: only, los proyectos de la
// instalación en su cuenta (nil: sin techo); caps, el techo en cada organización que la instaló; removed, las que la
// quitaron. Lee en mantenimiento: un techo que no se ve no puede dejar de valer.
func (s *Service) ceilings(ctx context.Context, app, user uuid.UUID) (only map[uuid.UUID]bool, caps map[uuid.UUID]authz.Ceiling, removed []uuid.UUID, err error) {
	ctx = rls.Maintenance(ctx, "aplicaciones instaladas: los techos de todas las organizaciones sobre una aplicación")
	rows, err := s.raw().Query(ctx, `SELECT org_id, scopes, project_ids, removed_at IS NOT NULL FROM app_installations
		WHERE app_id = $1 AND (user_id = $2 OR org_id IS NOT NULL)`, app, user)
	if err != nil {
		return nil, nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			org      *uuid.UUID
			scopes   []string
			projects []uuid.UUID
			gone     bool
		)
		if err := rows.Scan(&org, &scopes, &projects, &gone); err != nil {
			return nil, nil, nil, err
		}
		var set map[uuid.UUID]bool
		if projects != nil {
			set = make(map[uuid.UUID]bool, len(projects))
			for _, id := range projects {
				set[id] = true
			}
		}
		switch {
		case org == nil:
			only = set
		case gone:
			removed = append(removed, *org)
		default:
			c := authz.Ceiling{Permissions: map[authz.Action]bool{}, Projects: set}
			for _, sc := range scopes {
				c.Permissions[authz.Action(sc)] = true
			}
			if caps == nil {
				caps = map[uuid.UUID]authz.Ceiling{}
			}
			caps[*org] = c
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, nil, err
	}
	// Lo aprobado sin instalar también es un techo: los permisos que la aplicación pidió después no valen ahí.
	approved, err := s.raw().Query(ctx, `SELECT org_id, scopes FROM oauth_org_apps WHERE app_id = $1 AND scopes IS NOT NULL`, app)
	if err != nil {
		return nil, nil, nil, err
	}
	defer approved.Close()
	for approved.Next() {
		var (
			org    uuid.UUID
			scopes []string
		)
		if err := approved.Scan(&org, &scopes); err != nil {
			return nil, nil, nil, err
		}
		if _, installed := caps[org]; installed {
			continue
		}
		c := authz.Ceiling{Permissions: map[authz.Action]bool{}, ScopesOnly: true}
		for _, sc := range scopes {
			c.Permissions[authz.Action(sc)] = true
		}
		if caps == nil {
			caps = map[uuid.UUID]authz.Ceiling{}
		}
		caps[org] = c
	}
	return only, caps, removed, approved.Err()
}

// ---- lo instalado ----

// Installed es una aplicación instalada (o, en una organización, usada por sus miembros).
type Installed struct {
	AppID    uuid.UUID
	ClientID string
	Name     string
	HasLogo  bool
	// Scopes: instalada, lo más que puede; sin instalar, lo que puede pedir.
	Scopes    []string
	Active    bool // hay instalación vigente
	Removed   bool // una dueña la quitó
	Withdrawn bool // retirada de toda la instalación
	All       bool // sin límite de proyectos
	Projects  []uuid.UUID
	Members   int // miembros con una autorización viva (solo en una organización)
	LastUsed  *time.Time
}

// MyInstalls son las aplicaciones instaladas en la cuenta de quien pide.
func (s *Service) MyInstalls(ctx context.Context, c accounts.Caller) ([]Installed, error) {
	if c.Actor.IsAnonymous() || !c.Actor.IsHuman() {
		return nil, &accounts.Error{Kind: accounts.KindForbidden, Msg: "Las aplicaciones instaladas son de una persona."}
	}
	rows, err := s.raw().Query(ctx, `SELECT a.id, a.client_id, a.name, a.logo IS NOT NULL, i.scopes, i.project_ids,
			(SELECT max(g.last_used_at) FROM oauth_grants g WHERE g.app_id = a.id AND g.user_id = $1),
			EXISTS (SELECT 1 FROM app_withdrawals w WHERE w.app_id = a.id)
		FROM app_installations i JOIN oauth_apps a ON a.id = i.app_id
		WHERE i.user_id = $1 ORDER BY lower(a.name), a.id`, c.Actor.ID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Installed, error) {
		x := Installed{Active: true}
		err := r.Scan(&x.AppID, &x.ClientID, &x.Name, &x.HasLogo, &x.Scopes, &x.Projects, &x.LastUsed, &x.Withdrawn)
		x.All = x.Projects == nil
		return x, err
	})
}

// OrgInstalls son las aplicaciones que la organización instaló, aprobó o quitó, y las que sus miembros autorizaron y llegan a
// lo suyo. Solo dueñas. LastUsed es el último uso por un miembro, en lo de la organización o fuera.
func (s *Service) OrgInstalls(ctx context.Context, c accounts.Caller, org uuid.UUID) ([]Installed, error) {
	if err := s.authorizeOwner(ctx, c, Owner{OrgID: org}); err != nil {
		return nil, err
	}
	return s.OrgInstallList(ctx, org)
}

// OrgInstallList es OrgInstalls sin comprobar a quien pide: la llama quien ya comprobó que es dueña (la API, que lee con
// token y por eso no pasa por authorizeOwner).
func (s *Service) OrgInstallList(ctx context.Context, org uuid.UUID) ([]Installed, error) {
	rows, err := s.raw().Query(ctx, `WITH usadas AS (
			SELECT g.app_id, g.user_id, g.scopes, g.last_used_at FROM oauth_grants g
			JOIN org_members m ON m.org_id = $1 AND m.user_id = g.user_id
			WHERE g.revoked_at IS NULL AND (g.org_ids IS NULL AND g.project_ids IS NULL OR $1 = ANY (g.org_ids)
				OR EXISTS (SELECT 1 FROM projects p WHERE p.org_id = $1 AND p.id = ANY (g.project_ids)))
		), apps AS (
			SELECT app_id FROM usadas
			UNION SELECT app_id FROM app_installations WHERE org_id = $1
			UNION SELECT app_id FROM oauth_org_apps WHERE org_id = $1
		)
		SELECT a.id, a.client_id, a.name, a.logo IS NOT NULL,
			COALESCE((SELECT o.scopes FROM oauth_org_apps o WHERE o.app_id = a.id AND o.org_id = $1), a.scopes), i.scopes, i.project_ids,
			i.id IS NOT NULL AND i.removed_at IS NULL, i.removed_at IS NOT NULL,
			(SELECT count(DISTINCT u.user_id) FROM usadas u WHERE u.app_id = a.id)::int,
			(SELECT max(u.last_used_at) FROM usadas u WHERE u.app_id = a.id),
			EXISTS (SELECT 1 FROM app_withdrawals w WHERE w.app_id = a.id)
		FROM apps x JOIN oauth_apps a ON a.id = x.app_id
		LEFT JOIN app_installations i ON i.app_id = a.id AND i.org_id = $1
		WHERE NOT a.builtin ORDER BY lower(a.name), a.id`, org)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Installed, error) {
		var x Installed
		var ceiling []string
		err := r.Scan(&x.AppID, &x.ClientID, &x.Name, &x.HasLogo, &x.Scopes, &ceiling, &x.Projects, &x.Active, &x.Removed, &x.Members, &x.LastUsed, &x.Withdrawn)
		if x.Active {
			x.Scopes = ceiling
		}
		x.All = x.Projects == nil
		return x, err
	})
}

// installationOf es la instalación vigente de la aplicación en una cuenta; false si no hay.
func (s *Service) installationOf(ctx context.Context, app, user uuid.UUID) (projects []uuid.UUID, ok bool, err error) {
	err = s.raw().QueryRow(ctx, `SELECT project_ids FROM app_installations WHERE app_id = $1 AND user_id = $2`, app, user).Scan(&projects)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	return projects, err == nil, err
}

// PersonalLimit dice a cuántos proyectos limita la instalación de la persona a esta aplicación; limited falso si no limita.
func (s *Service) PersonalLimit(ctx context.Context, app, user uuid.UUID) (n int, limited bool, err error) {
	projects, ok, err := s.installationOf(ctx, app, user)
	return len(projects), ok && projects != nil, err
}
