package accounts

// Traspaso con aceptación (docs/diseno/traspaso-de-proyecto.md): a una persona u organización que no administras se le pide,
// y lo acepta la persona, o una dueña de la organización. Pedir no da acceso a nada. Aceptar ejecuta el mismo traspaso que el
// directo (moveProject), con todo vuelto a comprobar.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/claves"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Los frenos para que pedir un traspaso no sirva para molestar. Hay además una sola petición pendiente por proyecto.
const (
	TransferRequestTTL         = invitationTTL
	MaxTransferRequestsPerDay  = 10                  // por persona que pide, en 24 horas
	MaxTransferRequestsPerDest = 3                   // de una persona al mismo destino, en 24 horas, aunque las anule
	MaxPendingTransferRequests = 20                  // sin contestar por destino
	TransferRejectedPause      = 30 * 24 * time.Hour // tras un rechazo, ni la misma organización ni la misma persona repiten
)

// TransferRequestGone es la respuesta a contestar o anular una petición que no está, exista o no lo que nombra.
const TransferRequestGone = "Esa petición de traspaso ya no está pendiente."

// transferNoDest es lo mismo para quien no existe y para lo que no se puede ver: no sirve para averiguar nombres.
const transferNoDest = "No hay ninguna persona ni organización con ese nombre a la que puedas pedírselo."

// permanentBlockers son los motivos de TransferBlocker que no se arreglan esperando: con ellos ni se pide.
var permanentBlockers = []string{"compartido", "moderacion", "derivados", "paquetes"}

// IncomingTransfer es una petición vista por quien la puede contestar. De lo que hay dentro del proyecto solo lleva cuántos:
// ni quiénes ni cómo se llaman.
type IncomingTransfer struct {
	ID          uuid.UUID
	Dest        store.Organization
	Origin      string // nombre corto de la organización que lo tiene
	Slug        string
	Visibility  string // la de ahora
	RequestedBy string
	Expires     time.Time

	Kept          int        // personas que conservan su acceso
	RequesterRole authz.Role // el que conserva quien lo pide; vacío si no conserva ninguno
	Teams         int
	Secrets       int
	Losses        store.CountTransferLossesRow

	project   store.Project
	requester store.User
}

// SeenTransfer es lo que quien acepta tenía delante: si cambió, tiene que volver a mirarlo.
type SeenTransfer struct {
	Visibility string
	Kept       int
}

// personOf es la persona de un espacio personal; uuid.Nil si es una organización.
func personOf(ctx context.Context, q *store.Queries, org uuid.UUID) (uuid.UUID, error) {
	owner, err := q.GetPersonalSpaceOwner(ctx, org)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, nil
	}
	return owner, err
}

// askable es a quién se le puede pedir: el espacio de una persona activa, o una organización que c puede ver. person es la
// del espacio personal.
func (s *Service) askable(ctx context.Context, c Caller, slug string) (to store.Organization, person uuid.UUID, err error) {
	gone := notFound(transferNoDest)
	to, err = s.q.GetOrgBySlug(ctx, slug)
	if errors.Is(err, pgx.ErrNoRows) {
		return to, person, gone
	}
	if err != nil {
		return to, person, err
	}
	if person, err = personOf(ctx, s.q, to.ID); err != nil {
		return to, person, err
	}
	if person != uuid.Nil {
		u, err := s.q.GetUser(ctx, person)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && (u.DisabledAt.Valid || u.DeletedAt.Valid) {
			return to, person, gone
		}
		return to, person, err
	}
	if to.Private {
		_, err := s.q.GetOrgMemberRole(rls.WithOrg(ctx, to.ID), store.GetOrgMemberRoleParams{OrgID: to.ID, UserID: c.Actor.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return to, person, gone
		}
		if err != nil {
			return to, person, err
		}
	}
	return to, person, nil
}

// RequestTransfer pide pasar p a una persona u organización donde c no puede crear proyectos; handle es su nombre corto y
// typed el del proyecto. La web pide además confirmar quién es.
func (s *Service) RequestTransfer(ctx context.Context, c Caller, p store.Project, handle, typed string, allow ...string) (store.ProjectTransferRequest, store.Organization, error) {
	var out store.ProjectTransferRequest
	var to store.Organization
	if err := s.mayTransfer(ctx, c, p); err != nil {
		return out, to, err
	}
	to, person, err := s.askable(ctx, c, strings.ToLower(strings.TrimPrefix(strings.TrimSpace(handle), "@")))
	if err != nil {
		return out, to, err
	}
	if to.ID == p.OrgID {
		return out, to, invalid("El proyecto ya es de «%s».", to.Slug)
	}
	if ok, err := s.CanReceive(ctx, c, to.ID); err != nil {
		return out, to, err
	} else if ok {
		return out, to, invalid("En «%s» puedes crear proyectos: traspásalo directamente, eligiéndolo en la lista.", to.Slug)
	}
	if strings.TrimSpace(typed) != p.Slug {
		return out, to, invalid("Para pedir el traspaso, escribe el nombre del proyecto exactamente: «%s».", p.Slug)
	}
	if err := transferable(p); err != nil {
		return out, to, err
	}
	if person != uuid.Nil {
		if mine, err := s.q.HasBlockedInviter(ctx, store.HasBlockedInviterParams{Blocker: c.Actor.ID, Inviter: person}); err != nil {
			return out, to, err
		} else if mine {
			return out, to, conflict("Tienes bloqueada a esa cuenta: desbloquéala antes de pedírselo.")
		}
	}
	// Las claves de la historia las confirma quien pide: quien acepta todavía no puede ver el proyecto.
	var gains []uuid.UUID
	if person != uuid.Nil {
		gains = []uuid.UUID{person}
	}
	confirmed, err := s.reviewMove(ctx, p, to.ID, allow, gains...)
	if err != nil {
		return out, to, err
	}
	all := rls.Maintenance(ctx, "traspaso: pedirlo toca dos organizaciones; cada consulta filtra por sus ids")
	err = s.txIn(all, nil, func(in context.Context, q *store.Queries) error {
		if err := LockAccess(in, q, []uuid.UUID{p.OrgID, to.ID}, nil, c.Actor.ID); err != nil {
			return err
		}
		if ok, err := Active(in, q, c.Actor.ID); err != nil {
			return err
		} else if !ok || !authz.New(q).Can(in, c.Actor, authz.ProjectDelete, authz.ProjectRes(p)) {
			return errStale
		}
		if err := q.LockTransferRequester(in, c.Actor.ID); err != nil {
			return err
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
		// Sin destino: lo que dependa de él (nombre ocupado, reglas) se mira al aceptar, y así pedir no dice qué hay allí.
		why, err := q.TransferBlocker(in, store.TransferBlockerParams{JigdProject: cur.JigdProject, ProjectID: cur.ID, Destination: uuid.Nil,
			Slug: cur.Slug, Origin: cur.OrgID, Private: cur.Visibility != authz.VisPublic})
		if err != nil {
			return err
		}
		if slices.Contains(permanentBlockers, why) {
			return conflict("%s", transferBlockers[why])
		}
		if err := q.ExpireTransferRequests(in, cur.ID); err != nil {
			return err
		}
		pending, err := q.GetProjectTransferRequest(in, store.GetProjectTransferRequestParams{ProjectID: cur.ID, OrgID: cur.OrgID})
		if err == nil {
			return conflict("Ya hay una petición sin contestar a @%s: anúlala antes de mandar otra.", pending.DestSlug)
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err := s.transferBrakes(in, q, c.Actor.ID, cur.OrgID, to.ID); err != nil {
			return err
		}
		if out, err = q.CreateTransferRequest(in, store.CreateTransferRequestParams{OrgID: cur.OrgID, ProjectID: cur.ID, DestOrgID: to.ID,
			RequestedBy: c.Actor.ID, ExpiresAt: ts(s.now().Add(TransferRequestTTL))}); err != nil {
			return err
		}
		from, err := q.GetOrg(in, cur.OrgID)
		if err != nil {
			return err
		}
		detail := map[string]any{"de": from.Slug + "/" + cur.Slug, "a": to.Slug}
		confirmed.Audit(detail)
		return audit.Write(in, q, audit.Event{OrgID: &from.ID, Action: audit.ProjectTransferRequested, ResourceKind: "project", ResourceID: cur.Slug, IP: c.IP,
			Detail: detail}.By(c.Actor))
	})
	switch {
	case errors.Is(err, errStale):
		return out, to, s.denied(ctx, c, &p.OrgID, authz.ProjectDelete, "project", p.Slug)
	case isUnique(err):
		return out, to, conflict("Ya hay una petición de traspaso sin contestar para este proyecto.")
	}
	return out, to, err
}

// transferBrakes son los topes de RequestTransfer. Va en su transacción, con el cerrojo de la organización de destino y el
// de quien pide.
func (s *Service) transferBrakes(ctx context.Context, q *store.Queries, by, origin, dest uuid.UUID) error {
	now := s.now()
	if no, err := q.RecentlyRejectedTransfer(ctx, store.RecentlyRejectedTransferParams{DestOrgID: dest, Origin: origin, UserID: by,
		Since: ts(now.Add(-TransferRejectedPause))}); err != nil {
		return err
	} else if no {
		return conflict("Allí rechazaron una petición hace poco: no se puede repetir todavía.")
	}
	sent, err := q.ListTransferRequestsSent(ctx, store.ListTransferRequestsSentParams{UserID: by, Since: ts(now.Add(-dailyWindow))})
	if err != nil {
		return err
	}
	var here []time.Time
	for _, x := range sent {
		if x.DestOrgID == dest {
			here = append(here, x.CreatedAt.Time)
		}
	}
	// Vuelve a caber cuando salgan de la ventana las que sobran.
	wait := func(oldest time.Time, what string) error {
		retry := oldest.Add(dailyWindow)
		in, at := waitFor(retry, now)
		return &Error{Kind: KindRate, Retry: retry.Sub(now), Msg: fmt.Sprintf("%s Puedes volver a pedirlo dentro de %s (a las %s UTC).", what, in, at)}
	}
	switch {
	case len(sent) >= MaxTransferRequestsPerDay:
		return wait(sent[len(sent)-MaxTransferRequestsPerDay].CreatedAt.Time,
			fmt.Sprintf("Llegaste al máximo de %d peticiones de traspaso en 24 horas.", MaxTransferRequestsPerDay))
	case len(here) >= MaxTransferRequestsPerDest:
		return wait(here[len(here)-MaxTransferRequestsPerDest],
			fmt.Sprintf("Ya se lo pediste %d veces en 24 horas.", MaxTransferRequestsPerDest))
	}
	n, err := q.CountPendingTransferRequests(ctx, dest)
	if err != nil {
		return err
	}
	if n >= MaxPendingTransferRequests {
		return conflict("Ese destino tiene demasiadas peticiones sin contestar. Vuelve a intentarlo más adelante.")
	}
	return nil
}

// CancelTransferRequest anula la petición pendiente de p. Puede quien podría traspasarlo, la mandara o no.
func (s *Service) CancelTransferRequest(ctx context.Context, c Caller, p store.Project, id uuid.UUID) (store.GetProjectTransferRequestRow, error) {
	var out store.GetProjectTransferRequestRow
	if err := s.mayTransfer(ctx, c, p); err != nil {
		return out, err
	}
	err := s.locked(ctx, p.OrgID, s.allowed(c, authz.ProjectDelete, authz.ProjectRes(p), p.OrgID, "project", p.Slug), nil, func(ctx context.Context, q *store.Queries) error {
		r, err := q.GetProjectTransferRequest(ctx, store.GetProjectTransferRequestParams{ProjectID: p.ID, OrgID: p.OrgID})
		if errors.Is(err, pgx.ErrNoRows) || err == nil && r.ID != id {
			return notFound(TransferRequestGone)
		}
		if err != nil {
			return err
		}
		if n, err := q.CloseTransferRequest(ctx, store.CloseTransferRequestParams{ID: id, Outcome: "cancelled"}); err != nil {
			return err
		} else if n == 0 {
			return notFound(TransferRequestGone)
		}
		out = r
		return audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: audit.ProjectTransferCancelled, ResourceKind: "project", ResourceID: p.Slug, IP: c.IP,
			Detail: map[string]any{"a": r.DestSlug}}.By(c.Actor))
	})
	return out, err
}

// receives dice si c puede contestar lo que requester pidió a dest: la persona del espacio personal, o una dueña de la
// organización. Con un bloqueo de por medio no le llega, y quien lo mandó no lo nota.
func receives(ctx context.Context, q *store.Queries, c Caller, dest, requester uuid.UUID) (bool, error) {
	if c.Actor.Token != nil || !c.Actor.IsHuman() {
		return false, nil
	}
	role, err := q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: dest, UserID: c.Actor.ID})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && role != string(authz.RoleOwner) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if person, err := personOf(ctx, q, dest); err != nil || person != uuid.Nil && person != c.Actor.ID {
		return false, err
	}
	if _, err := q.GetOrgBlockOf(ctx, store.GetOrgBlockOfParams{OrgID: dest, Roots: []uuid.UUID{requester}}); err == nil {
		return false, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return false, err
	}
	blocked, err := q.BlocksBetween(ctx, store.BlocksBetweenParams{RootA: []uuid.UUID{c.Actor.ID}, RootB: []uuid.UUID{requester}})
	return err == nil && !blocked, err
}

// loadIncoming lee la petición id dirigida a dest si c puede contestarla; a quien no, se le responde como si no existiera.
// ctx va en mantenimiento.
func loadIncoming(ctx context.Context, q *store.Queries, c Caller, dest store.Organization, id uuid.UUID) (IncomingTransfer, error) {
	var out IncomingTransfer
	gone := notFound(TransferRequestGone)
	r, err := q.GetTransferRequest(ctx, store.GetTransferRequestParams{ID: id, DestOrgID: dest.ID})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (r.ProjectID == nil || r.RequestedBy == nil) {
		return out, gone
	}
	if err != nil {
		return out, err
	}
	if ok, err := receives(ctx, q, c, dest.ID, *r.RequestedBy); err != nil {
		return out, err
	} else if !ok {
		return out, gone
	}
	p, err := q.GetProjectByID(ctx, *r.ProjectID)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && p.OrgID != r.OrgID {
		return out, gone
	}
	if err != nil {
		return out, err
	}
	from, err := q.GetOrg(ctx, r.OrgID)
	if err != nil {
		return out, err
	}
	u, err := q.GetUser(ctx, *r.RequestedBy)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && (u.DisabledAt.Valid || u.DeletedAt.Valid) {
		return out, gone
	}
	if err != nil {
		return out, err
	}
	out = IncomingTransfer{ID: r.ID, Dest: dest, Origin: from.Slug, Slug: p.Slug, Visibility: p.Visibility, RequestedBy: u.Handle,
		Expires: r.ExpiresAt.Time, project: p, requester: u}
	kept, err := q.ListTransferKeptAccess(ctx, store.ListTransferKeptAccessParams{ProjectID: p.ID, Origin: p.OrgID})
	if err != nil {
		return out, err
	}
	out.Kept = len(kept)
	for _, k := range kept {
		if k.Handle == u.Handle {
			out.RequesterRole = authz.Role(k.Role)
		}
	}
	return out, nil
}

// ReadIncomingTransfer es la petición con lo que se pierde, para decidir.
func (s *Service) ReadIncomingTransfer(ctx context.Context, c Caller, dest store.Organization, id uuid.UUID) (IncomingTransfer, error) {
	ctx = rls.Maintenance(ctx, "traspaso: quien recibe lee una petición de otra organización; cada consulta filtra por sus ids")
	out, err := loadIncoming(ctx, s.q, c, dest, id)
	if err != nil {
		return out, err
	}
	teams, err := s.q.ListTransferLostTeams(ctx, out.project.ID)
	if err != nil {
		return out, err
	}
	secrets, err := s.q.ListTaskSecrets(ctx, out.project.ID)
	if err != nil {
		return out, err
	}
	out.Teams, out.Secrets = len(teams), len(secrets)
	out.Losses, err = s.q.CountTransferLosses(ctx, store.CountTransferLossesParams{ProjectID: out.project.ID, Origin: out.project.OrgID})
	return out, err
}

// AcceptTransfer acepta la petición: vuelve a comprobarlo todo (quien pidió sigue pudiendo, quien acepta también, y las
// condiciones del traspaso) y lo ejecuta. Quien acepta queda como dueño del proyecto. La web pide además confirmar quién es.
func (s *Service) AcceptTransfer(ctx context.Context, c Caller, dest store.Organization, id uuid.UUID, seen SeenTransfer) (store.Project, IncomingTransfer, error) {
	req, err := s.ReadIncomingTransfer(ctx, c, dest, id)
	if err != nil {
		return store.Project{}, req, err
	}
	// Lo que confirmó quien lo pidió vale; lo anotado después no, y a quien acepta no se le dice dónde está.
	if _, err := s.reviewMove(ctx, req.project, dest.ID, nil, c.Actor.ID); err != nil {
		var stop *claves.Stop
		if !errors.As(err, &stop) {
			return store.Project{}, req, err
		}
		if stop.Running || stop.Failed {
			return store.Project{}, req, conflict("Todavía se está mirando si la historia del proyecto lleva claves. Vuelve a aceptar en unos minutos.")
		}
		if !stop.KnownAt(req.Expires.Add(-TransferRequestTTL)) {
			return store.Project{}, req, conflict("El proyecto tiene claves sin resolver que no estaban cuando se pidió el traspaso: @%s tiene que resolverlas o volver a pedirlo.", req.RequestedBy)
		}
	}
	out, err := s.moveProject(ctx, c, req.project, dest, move{
		accounts: []uuid.UUID{req.requester.ID},
		check: func(in context.Context, q *store.Queries, az *authz.Authorizer) error {
			cur, err := loadIncoming(in, q, c, dest, id)
			if err != nil {
				return err
			}
			if !az.Can(in, c.Actor, authz.OrgProjectCreate, authz.OrgRes(dest.ID)) {
				return errStale
			}
			// Quien lo pidió, como cuenta: ni la red ni la sesión de quien acepta son las suyas.
			other := authz.WithoutOrigin(authz.WithoutSession(in))
			if !az.Can(other, authz.ActorOf(cur.requester), authz.ProjectDelete, authz.ProjectRes(cur.project)) {
				return conflict("@%s ya no puede traspasar este proyecto: la petición no vale.", cur.RequestedBy)
			}
			return nil
		},
		last: func(in context.Context, q *store.Queries, cur store.Project) error {
			if cur.Visibility != seen.Visibility {
				return conflict("La visibilidad del proyecto cambió. Revísalo y vuelve a aceptar.")
			}
			kept, err := q.ListTransferKeptAccess(in, store.ListTransferKeptAccessParams{ProjectID: cur.ID, Origin: cur.OrgID})
			if err != nil {
				return err
			}
			if len(kept) != seen.Kept {
				return conflict("Cambió quién conserva el acceso. Revísalo y vuelve a aceptar.")
			}
			if n, err := q.CloseTransferRequest(in, store.CloseTransferRequestParams{ID: id, Outcome: "accepted"}); err != nil {
				return err
			} else if n == 0 {
				return notFound(TransferRequestGone)
			}
			return nil
		},
		deny: func(ctx context.Context) error {
			return s.denied(rls.WithOrg(ctx, dest.ID), c, &dest.ID, authz.OrgProjectCreate, "org", dest.Slug)
		},
		detail: map[string]any{"pedido_por": req.RequestedBy},
	})
	return out, req, err
}

// RejectTransfer rechaza la petición: el proyecto no se toca.
func (s *Service) RejectTransfer(ctx context.Context, c Caller, dest store.Organization, id uuid.UUID) (IncomingTransfer, error) {
	var out IncomingTransfer
	all := rls.Maintenance(ctx, "traspaso: rechazarlo toca dos organizaciones; cada consulta filtra por sus ids")
	err := s.txIn(all, nil, func(in context.Context, q *store.Queries) error {
		first, err := loadIncoming(in, q, c, dest, id)
		if err != nil {
			return err
		}
		if err := LockAccess(in, q, []uuid.UUID{first.project.OrgID, dest.ID}, nil, c.Actor.ID); err != nil {
			return err
		}
		if ok, err := Active(in, q, c.Actor.ID); err != nil {
			return err
		} else if !ok {
			return invalid("Esa cuenta está desactivada.")
		}
		if out, err = loadIncoming(in, q, c, dest, id); err != nil {
			return err
		}
		if n, err := q.CloseTransferRequest(in, store.CloseTransferRequestParams{ID: id, Outcome: "rejected"}); err != nil {
			return err
		} else if n == 0 {
			return notFound(TransferRequestGone)
		}
		detail := map[string]any{"de": out.Origin + "/" + out.Slug, "a": dest.Slug}
		for _, org := range []uuid.UUID{out.project.OrgID, dest.ID} {
			if err := audit.Write(in, q, audit.Event{OrgID: &org, Action: audit.ProjectTransferRejected, ResourceKind: "project", ResourceID: out.Slug, IP: c.IP,
				Detail: detail}.By(c.Actor)); err != nil {
				return err
			}
		}
		return nil
	})
	return out, err
}
