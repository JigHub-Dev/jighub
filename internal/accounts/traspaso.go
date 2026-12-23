package accounts

// Traspasar un proyecto a otra dueña (docs/diseno/traspaso-de-proyecto.md). El proyecto de jig no cambia de nombre: cambia la
// organización de su fila y de todo lo que cuelga de ella (jighub_traspasar_proyecto), y la dirección vieja queda reservada.
// jig se entera después por el repaso de la cola (`project_group`), que insiste hasta que coinciden.

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/claves"
	"jighub/internal/quota"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// transferBlockers es lo que se le dice a quien no puede traspasar todavía, por el motivo que da TransferBlocker.
var transferBlockers = map[string]string{
	"compartido": "Otra organización de esta instalación tiene registrado el mismo proyecto de jig: no se traspasa mientras sean dos.",
	"nombre":     "En el destino ese nombre ya está ocupado, o reservado por un proyecto que se traspasó desde allí.",
	"moderacion": "La administración tiene cerrado el proyecto o una de las dos organizaciones: no se traspasa hasta que se levante.",
	"derivados":  "No es público y tiene copias (derivados), que no pueden quedar en una organización distinta de la de su original.",
	"paquetes":   "Tiene paquetes publicados. Su dirección lleva la organización, así que todavía no se puede traspasar un proyecto con paquetes.",
	"importando": "Hay una importación o una migración sin terminar. Espera a que acabe o cancélala.",
	"propuesta":  "Hay una propuesta uniéndose. Espera a que jig la conteste.",
	"tareas":     "Hay tareas en marcha o en cola. Espera a que acaben o cancélalas.",
	"subida":     "Hay una subida en curso. Vuelve a intentarlo en unos minutos.",
}

// TransferPreview es lo que la pantalla enseña antes de confirmar.
type TransferPreview struct {
	Pending *store.GetProjectTransferRequestRow // la petición sin contestar, si la hay (traspaso_peticiones.go)
	Kept    []store.ListTransferKeptAccessRow   // conservan su acceso: dado persona a persona
	Teams   []store.ListTransferLostTeamsRow    // equipos de la organización de origen que dejan de tener acceso
	Secrets []string                            // secretos de tareas que se borran
	Losses  store.CountTransferLossesRow
}

// mayTransfer es quién: una persona con su sesión, dueña de la organización de origen.
func (s *Service) mayTransfer(ctx context.Context, c Caller, p store.Project) error {
	if c.Actor.Token != nil || !c.Actor.IsHuman() {
		return forbidden("Un proyecto lo traspasa una persona con su sesión en la web, no un token ni un agente.")
	}
	return s.must(ctx, c, authz.ProjectDelete, authz.ProjectRes(p), &p.OrgID, "project", p.Slug)
}

// PreviewTransfer junta lo que pasará. Solo para quien puede traspasarlo.
func (s *Service) PreviewTransfer(ctx context.Context, c Caller, p store.Project) (TransferPreview, error) {
	var out TransferPreview
	if err := s.mayTransfer(ctx, c, p); err != nil {
		return out, err
	}
	ctx = rls.WithOrg(ctx, p.OrgID)
	var err error
	if out.Kept, err = s.q.ListTransferKeptAccess(ctx, store.ListTransferKeptAccessParams{ProjectID: p.ID, Origin: p.OrgID}); err != nil {
		return out, err
	}
	if out.Teams, err = s.q.ListTransferLostTeams(ctx, p.ID); err != nil {
		return out, err
	}
	secrets, err := s.q.ListTaskSecrets(ctx, p.ID)
	if err != nil {
		return out, err
	}
	for _, x := range secrets {
		out.Secrets = append(out.Secrets, x.Name)
	}
	if out.Losses, err = s.q.CountTransferLosses(ctx, store.CountTransferLossesParams{ProjectID: p.ID, Origin: p.OrgID}); err != nil {
		return out, err
	}
	pending, err := s.q.GetProjectTransferRequest(ctx, store.GetProjectTransferRequestParams{ProjectID: p.ID, OrgID: p.OrgID})
	switch {
	case err == nil:
		out.Pending = &pending
	case !errors.Is(err, pgx.ErrNoRows):
		return out, err
	}
	return out, nil
}

// CanReceive dice si c puede traer un proyecto a esa organización sin que nadie lo acepte: crear proyectos en ella y, si es
// el espacio personal de alguien, ser esa persona. A las demás se les pide (RequestTransfer).
func (s *Service) CanReceive(ctx context.Context, c Caller, dest uuid.UUID) (bool, error) {
	ctx = rls.WithOrg(ctx, dest)
	if !s.az.Can(ctx, c.Actor, authz.OrgProjectCreate, authz.OrgRes(dest)) {
		return false, nil
	}
	owner, err := s.q.GetPersonalSpaceOwner(ctx, dest)
	if errors.Is(err, pgx.ErrNoRows) {
		return true, nil
	}
	return err == nil && owner == c.Actor.ID, err
}

// TransferVisibility es con qué visibilidad llega: lo interno pasa a privado, porque en el destino lo vería gente que antes no.
func TransferVisibility(v string) string {
	if v == authz.VisInternal {
		return authz.VisPrivate
	}
	return v
}

// reviewMove mira la historia si al pasar p a `dest` lo vería alguien que ahora no (extra: cuentas que ganan acceso).
func (s *Service) reviewMove(ctx context.Context, p store.Project, dest uuid.UUID, allow []string, extra ...uuid.UUID) (*claves.Stop, error) {
	if s.Secrets == nil {
		return nil, nil
	}
	cur, err := s.q.GetProjectByID(rls.WithOrg(ctx, p.OrgID), p.ID)
	if err != nil {
		return nil, err
	}
	moved := cur
	moved.OrgID, moved.Visibility = dest, TransferVisibility(cur.Visibility)
	more, err := claves.MoreReaders(ctx, s.q, cur, moved, extra...)
	if err != nil || !more {
		return nil, err
	}
	return s.Secrets.Review(ctx, cur, allow)
}

// transferable son las negativas que se leen en la fila del proyecto.
func transferable(p store.Project) error {
	switch {
	case p.ArchivedAt.Valid:
		return conflict("Está archivado: reábrelo antes de traspasarlo.")
	case p.JigdDoubtMs != nil:
		return errInDoubt
	case Replaced(p.JigdProject):
		return conflict("Este registro está desligado de jig: no se traspasa.")
	case p.VisibilityCap != nil && *p.VisibilityCap != authz.VisPublic:
		return conflict("Es una copia de un proyecto que no es público: no cambia de organización.")
	}
	return nil
}

// TransferProject pasa el proyecto a dest. typed es el nombre corto que la persona escribió; la web pide además confirmar
// quién es.
//
// Si allí lo ve alguien que ahora no, antes se mira la historia: con claves sin resolver no se mueve (*claves.Stop) salvo que
// allow confirme sus rutas.
func (s *Service) TransferProject(ctx context.Context, c Caller, p store.Project, dest store.Organization, typed string, allow ...string) (store.Project, error) {
	if err := s.mayTransfer(ctx, c, p); err != nil {
		return p, err
	}
	if dest.ID == p.OrgID {
		return p, invalid("El proyecto ya es de «%s».", dest.Slug)
	}
	if ok, err := s.CanReceive(ctx, c, dest.ID); err != nil {
		return p, err
	} else if !ok {
		_ = s.denied(rls.WithOrg(ctx, dest.ID), c, &dest.ID, authz.OrgProjectCreate, "org", dest.Slug)
		return p, forbidden("Solo puedes traspasarlo a tu espacio personal o a una organización donde puedas crear proyectos. A las demás se lo puedes pedir.")
	}
	if strings.TrimSpace(typed) != p.Slug {
		return p, invalid("Para traspasarlo, escribe el nombre del proyecto exactamente: «%s».", p.Slug)
	}
	confirmed, err := s.reviewMove(ctx, p, dest.ID, allow, c.Actor.ID)
	if err != nil {
		return p, err
	}
	detail := map[string]any{}
	confirmed.Audit(detail)
	return s.moveProject(ctx, c, p, dest, move{
		detail: detail,
		check: func(in context.Context, _ *store.Queries, az *authz.Authorizer) error {
			if !az.Can(in, c.Actor, authz.ProjectDelete, authz.ProjectRes(p)) || !az.Can(in, c.Actor, authz.OrgProjectCreate, authz.OrgRes(dest.ID)) {
				return errStale
			}
			return nil
		},
		deny: func(ctx context.Context) error {
			return s.denied(ctx, c, &p.OrgID, authz.ProjectDelete, "project", p.Slug)
		},
	})
}

// move es lo que distingue un traspaso directo de uno aceptado. Quién ejecuta queda como dueño del proyecto en el destino.
type move struct {
	accounts []uuid.UUID // además de quien ejecuta: las otras cuentas de las que depende
	// check corre con los cerrojos de acceso tomados: quien tiene que poder, puede todavía. errStale se contesta con deny.
	check func(ctx context.Context, q *store.Queries, az *authz.Authorizer) error
	// last corre con la fila del proyecto bloqueada y todo comprobado, justo antes de moverlo. Puede ser nil.
	last   func(ctx context.Context, q *store.Queries, cur store.Project) error
	deny   func(ctx context.Context) error
	detail map[string]any // se añade a la auditoría y a los avisos
}

// moveProject comprueba todas las condiciones y traspasa. Quien llama ya autorizó. No hay llamadas a jig ni segunda conexión
// dentro de la transacción.
func (s *Service) moveProject(ctx context.Context, c Caller, p store.Project, dest store.Organization, m move) (store.Project, error) {
	if authz.DiskFull() {
		return p, forbidden(authz.DiskFullMessage)
	}
	if err := transferable(p); err != nil {
		return p, err
	}
	if err := CheckVisibleName(rls.WithOrg(ctx, dest.ID), s.q, p.Name, dest.Slug); err != nil {
		return p, err
	}
	if s.TransferFits != nil { // abre sus conexiones: antes de la transacción
		if err := s.TransferFits(ctx, p, dest.ID); err != nil {
			err = AsQuotaError(err)
			QuotaRejected(rls.WithOrg(ctx, dest.ID), s.q, err, audit.Event{IP: c.IP}.By(c.Actor))
			return p, err
		}
	}
	all := rls.Maintenance(ctx, "traspaso de un proyecto: toca dos organizaciones; cada consulta filtra por sus ids")
	var out store.Project
	err := s.txIn(all, nil, func(in context.Context, q *store.Queries) error {
		if err := LockAccess(in, q, []uuid.UUID{p.OrgID, dest.ID}, nil, append(slices.Clone(m.accounts), c.Actor.ID)...); err != nil {
			return err
		}
		if ok, err := Active(in, q, c.Actor.ID); err != nil {
			return err
		} else if !ok {
			return errStale
		}
		if err := m.check(in, q, authz.New(q)); err != nil {
			return err
		}
		from, err := q.GetOrg(in, p.OrgID)
		if err != nil {
			return err
		}
		to, err := q.GetOrg(in, dest.ID)
		if err != nil {
			return err
		}
		if err := s.Quota.Check(in, q, to.ID, quota.Projects, 1); err != nil {
			return AsQuotaError(err)
		}
		cur, err := q.LockProjectForTransfer(in, p.ID)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && (cur.OrgID != p.OrgID || cur.Slug != p.Slug) {
			return conflict("El proyecto cambió mientras lo confirmabas. Vuelve a abrir la página.")
		}
		if err != nil {
			return err
		}
		if err := transferable(cur); err != nil {
			return err
		}
		visibility := TransferVisibility(cur.Visibility)
		if err := CheckOrgAllows(to, visibility); err != nil {
			return err
		}
		if err := CheckVisibilityRule(in, q, to.ID, visibility); err != nil {
			return err
		}
		if err := CheckMemberVisibility(in, q, c.Actor, to.ID, visibility); err != nil { // traerlo abierto es abrirlo allí
			return err
		}
		why, err := q.TransferBlocker(in, store.TransferBlockerParams{JigdProject: cur.JigdProject, ProjectID: cur.ID, Destination: to.ID,
			Slug: cur.Slug, Origin: from.ID, Private: cur.Visibility != authz.VisPublic})
		if err != nil {
			return err
		}
		if msg, ok := transferBlockers[why]; ok {
			return conflict("%s", msg)
		}
		if m.last != nil {
			if err := m.last(in, q, cur); err != nil {
				return err
			}
		}
		if err := q.CloseProjectTransferRequests(in, cur.ID); err != nil {
			return err
		}
		// La base copia los accesos sin su fecha de caducidad ni a lo que vuelven: se guardan y se vuelven a poner.
		dated, err := q.ListDatedProjectRoles(in, cur.ID)
		if err != nil {
			return err
		}
		// Quien el destino vetó (y sus agentes) no llega con su rol.
		if err := q.DeleteVetoedProjectRoles(in, store.DeleteVetoedProjectRolesParams{ProjectID: cur.ID, OrgID: to.ID}); err != nil {
			return err
		}
		if err := q.TransferProject(in, store.TransferProjectParams{ProjectID: cur.ID, Origin: from.ID, Destination: to.ID, Actor: c.Actor.ID}); err != nil {
			return err
		}
		if err := q.CopyDiscussionLabelFollows(in, store.CopyDiscussionLabelFollowsParams{ProjectID: cur.ID, Origin: from.ID}); err != nil {
			return err
		}
		if err := q.DropOriginDiscussionLabelFollows(in, store.DropOriginDiscussionLabelFollowsParams{ProjectID: cur.ID, Origin: from.ID}); err != nil {
			return err
		}
		for _, d := range dated {
			if d.UserID == nil {
				continue
			}
			if _, err := q.SetProjectRoleChain(in, store.SetProjectRoleChainParams{Project: cur.ID, Member: *d.UserID, Role: d.Role, ExpiresAt: d.ExpiresAt,
				SetBy: d.ExpiresSetBy, FallbackRole: d.FallbackRole, FallbackExpiresAt: d.FallbackExpiresAt, Fallback2Role: d.Fallback2Role,
				Fallback2ExpiresAt: d.Fallback2ExpiresAt}); err != nil {
				return err
			}
		}
		// El tipo de issue es de la organización: en la nueva queda el que se llame igual, o ninguno.
		if err := q.SeedIssueTypes(in, to.ID); err != nil {
			return err
		}
		if err := q.MoveIssueTypesToOrg(in, store.MoveIssueTypesToOrgParams{OrgID: to.ID, ProjectID: cur.ID}); err != nil {
			return err
		}
		// De dónde llegaban las visitas era cosa de la dueña de antes: las cifras pasan con el proyecto, los dominios no.
		if err := q.DeleteTrafficReferrers(in, cur.ID); err != nil {
			return err
		}
		if out, err = q.GetProjectByID(in, cur.ID); err != nil {
			return err
		}
		detail := map[string]any{"de": from.Slug + "/" + cur.Slug, "a": to.Slug + "/" + cur.Slug, "antes": cur.Visibility, "después": out.Visibility}
		maps.Copy(detail, m.detail)
		for _, org := range []uuid.UUID{from.ID, to.ID} {
			if err := audit.Write(in, q, audit.Event{OrgID: &org, Action: audit.ProjectTransferred, ResourceKind: "project", ResourceID: cur.Slug, IP: c.IP,
				Detail: detail}.By(c.Actor)); err != nil {
				return err
			}
		}
		owners, err := q.ListTransferNotified(in, []uuid.UUID{from.ID, to.ID})
		if err != nil {
			return err
		}
		for _, handle := range owners {
			if err := audit.Write(in, q, audit.Event{Action: audit.ProjectTransferNotice, ResourceKind: "user", ResourceID: handle,
				Detail: map[string]any{"de": detail["de"], "a": detail["a"], "por": c.Actor.Handle, "pedido_por": detail["pedido_por"]}}); err != nil {
				return err
			}
		}
		return nil
	})
	switch {
	case errors.Is(err, errStale):
		return p, m.deny(ctx)
	case isUnique(err):
		return p, conflict("%s", transferBlockers["nombre"])
	case err != nil:
		QuotaRejected(rls.WithOrg(ctx, dest.ID), s.q, err, audit.Event{IP: c.IP}.By(c.Actor))
		return p, err
	}
	after := context.WithoutCancel(ctx)
	if out.Visibility != p.Visibility {
		s.ConfirmClosed(after, out.JigdProject)
	}
	if s.ProjectMoved != nil {
		s.ProjectMoved(after, out)
	}
	return out, nil
}

// MovedProject es el proyecto que estaba en esa dirección y se traspasó, si actor puede verlo. moved dice si la dirección es de
// un traspaso, se pueda ver o no.
func MovedProject(ctx context.Context, q store.Querier, az *authz.Authorizer, org uuid.UUID, slug string, actor authz.Actor) (p store.Project, moved, visible bool) {
	to, err := q.GetProjectRedirect(rls.WithOrg(ctx, org), store.GetProjectRedirectParams{OrgID: org, Slug: slug})
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			slog.ErrorContext(ctx, "traspaso: no se pudo leer la dirección de antes", "error", err)
		}
		return p, false, false
	}
	if to == nil { // el proyecto se borró después; el nombre sigue reservado
		return p, true, false
	}
	p, err = q.GetProjectByID(rls.Maintenance(ctx, "traspaso: la dirección de antes lleva a la organización de ahora"), *to)
	if err != nil || p.JigdDoubtMs != nil || !az.Can(rls.WithOrg(ctx, p.OrgID), actor, authz.ProjectRead, authz.ProjectRes(p)) {
		return store.Project{}, true, false
	}
	return p, true, true
}
