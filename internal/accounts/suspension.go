package accounts

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Suspender una cuenta (docs/CUENTAS-Y-PERMISOS.md, «Suspender una cuenta»): es desactivarla y además cerrar sus agentes y
// esconder sus proyectos. Nada se borra, y levantarla devuelve lo que la suspensión cambió.

const maxSuspensionReason = 1000

// suspensionHidden es lo que la suspensión cerró o escondió.
type suspensionHidden struct {
	WasDisabled bool     `json:"was_disabled,omitempty"` // ya estaba desactivada: levantar no la reactiva
	Agents      []string `json:"agents,omitempty"`
	// Closed son todas las organizaciones suspendidas, públicas o no: sus aplicaciones no valen (oauth.sql lee "closed").
	Closed   []uuid.UUID          `json:"closed,omitempty"`
	Orgs     []uuid.UUID          `json:"orgs,omitempty"`     // eran públicas
	Projects map[uuid.UUID]string `json:"projects,omitempty"` // la visibilidad que tenían
	// Sus salidas pausadas y lo ocultado en proyectos ajenos (suspension_salidas.go).
	Webhooks    []uuid.UUID        `json:"webhooks,omitempty"`
	PushMirrors []uuid.UUID        `json:"push_mirrors,omitempty"` // envíos a repositorios externos
	Comments    []uuid.UUID        `json:"comments,omitempty"`     // ids de conv_moderation
	Discussions []hiddenDiscussion `json:"discussions,omitempty"`
}

// suspension lee lo que escondió la suspensión de una persona; found es falso si no está suspendida.
func (s *Service) suspension(ctx context.Context, user uuid.UUID) (h suspensionHidden, reason string, found bool, err error) {
	row, err := s.q.GetSuspension(ctx, user)
	if errors.Is(err, pgx.ErrNoRows) {
		return h, "", false, nil
	}
	if err != nil {
		return h, "", false, err
	}
	return h, row.Reason, true, json.Unmarshal(row.Hidden, &h)
}

// Suspend suspende a una persona. Se puede repetir: completa lo que hubiera quedado a medias (jig sin responder).
func (s *Service) Suspend(ctx context.Context, c Caller, handle, reason string) (store.User, error) {
	if err := s.mustAdmin(ctx, c, "cuentas"); err != nil {
		return store.User{}, err
	}
	if reason = strings.TrimSpace(reason); reason == "" || utf8.RuneCountInString(reason) > maxSuspensionReason {
		return store.User{}, errCon1(KindInvalid, textos.OrgGEscribeMotivo, maxSuspensionReason)
	}
	u, err := s.userByHandle(ctx, strings.TrimPrefix(strings.TrimSpace(handle), "@"))
	if err != nil {
		return u, err
	}
	if u.Kind != "person" {
		return u, errFijo(KindInvalid, textos.OrgGSuspendePersonas)
	}
	if u.ID == c.Actor.ID || u.IsInstanceAdmin {
		return u, errFijo(KindInvalid, textos.OrgGNoSuspendeAdmin)
	}
	h, saved, found, err := s.suspension(ctx, u.ID)
	if err != nil {
		return u, err
	}
	if found {
		reason = saved
	}
	agents, err := s.q.ListAgentsOfUser(ctx, &u.ID)
	if err != nil {
		return u, err
	}
	for _, a := range agents {
		if !a.DisabledAt.Valid && !slices.Contains(h.Agents, a.Handle) {
			h.Agents = append(h.Agents, a.Handle)
		}
	}
	// También si ya estaba desactivada: lo que emitió o aprobó no sigue vivo.
	var cut CutDone
	all := cutEverywhere(ctx)
	err = s.tx(all, nil, func(q *store.Queries) error {
		if err := lockOut(all, q, u.ID); err != nil {
			return err
		}
		// La cuenta se cierra en la misma transacción que corta: quien esperaba su cerrojo para dar algo ya la ve desactivada.
		cur, err := q.GetUser(all, u.ID)
		if err != nil {
			return err
		}
		// Si ya estaba desactivada se decide con el cerrojo tomado y la fila recién leída: pudieron desactivarla mientras se
		// esperaba, y levantar la suspensión no debe reactivarla. Una suspensión ya guardada manda.
		switch row, err := q.GetSuspension(all, u.ID); {
		case errors.Is(err, pgx.ErrNoRows):
			h.WasDisabled = cur.DisabledAt.Valid
		case err != nil:
			return err
		default:
			var before suspensionHidden
			if err := json.Unmarshal(row.Hidden, &before); err != nil {
				return err
			}
			h.WasDisabled = before.WasDisabled
		}
		// El rastro va en la transacción del corte: si algo falla después, levantar la suspensión sabe qué devolver.
		raw, err := json.Marshal(h)
		if err != nil {
			return err
		}
		if !cur.DisabledAt.Valid {
			if cur.IsInstanceAdmin {
				if err := lastAdminGuard(all, q, cur.ID, "suspender"); err != nil {
					return err
				}
			}
			if err := q.SetUserDisabled(all, store.SetUserDisabledParams{ID: cur.ID, DisabledAt: ts(s.now())}); err != nil {
				return err
			}
			if err := audit.Write(all, q, audit.Event{Action: audit.UserDisabled, ResourceKind: "user", ResourceID: u.Handle, IP: c.IP}.By(c.Actor)); err != nil {
				return err
			}
		}
		if err := q.SaveSuspension(all, store.SaveSuspensionParams{UserID: u.ID, SuspendedBy: &c.Actor.ID, Reason: reason, Hidden: raw}); err != nil {
			return err
		}
		stop, theirs := stopsFor(u.Kind)
		if cut, err = RevokeAccess(all, q, Cut{User: u.ID, By: &c.Actor.ID, Reason: "cuenta suspendida", Stop: stop, StopAgents: theirs}); err != nil { // idioma: no (se guarda y va a la auditoría)
			return err
		}
		if u.Kind == "person" {
			n, err := q.RevokeUnclaimedLinksReaching(all, u.ID)
			if err != nil {
				return err
			}
			cut.Invitations += n
		}
		return audit.Write(all, q, audit.Event{Action: audit.UserSuspended, ResourceKind: "user", ResourceID: u.Handle, IP: c.IP,
			Detail: cut.detail(map[string]any{"motivo": reason})}.By(c.Actor))
	})
	if err != nil {
		return u, err
	}
	s.NotifyRevokedRunners(ctx, cut.Runners, "cuenta suspendida") // idioma: no (se guarda y va a la auditoría)
	s.stopRuns(ctx, cut.Runs)
	// Desde aquí se cierra: nada se detiene en lo primero que falle, y cerrar la pestaña no lo corta.
	ctx = context.WithoutCancel(ctx)
	// Las organizaciones se miran con la cuenta ya desactivada: de dos dueñas suspendidas a la vez, la que llega después ve a
	// la otra fuera.
	var errs []error
	orgs, theirs, show, err := s.orphaned(ctx, c, u, &h)
	if err != nil {
		// Sin lo escondido guardado no se esconde nada (no se sabría devolverlo); sus agentes se cierran igual.
		orgs, theirs, show = nil, nil, nil
		errs = append(errs, errVisto(KindInvalid, func(ctx context.Context) string { return textos.OrgGFaltanOrgs.T(ctx, err) }))
	}
	agents = append(agents, theirs...)
	if err := s.pauseOutgoing(ctx, u.ID, h.Agents, h.Closed); err != nil {
		errs = append(errs, err)
	}
	for _, a := range agents {
		if !a.DisabledAt.Valid {
			if _, err := s.setDisabled(ctx, c, a.Handle, true); err != nil {
				errs = append(errs, err)
			}
		}
	}
	pending, err := s.closeAll(ctx, c, show)
	if err != nil {
		errs = append(errs, err)
	}
	for _, o := range orgs {
		if !o.Private {
			if err := s.forceOrgPrivate(ctx, c, o, true); err != nil {
				errs = append(errs, err)
			}
		}
	}
	if len(pending) > 0 {
		names := make([]string, len(pending))
		for i, p := range pending {
			names[i] = p.Slug
		}
		return u, errVisto(KindInvalid, func(ctx context.Context) string {
			return textos.OrgGFaltanProyectos.T(ctx, strings.Join(names, ", "), err)
		})
	}
	return u, errors.Join(errs...)
}

// orphaned apunta en h lo que la suspensión de u cierra de las organizaciones que se quedan sin dueña activa, lo guarda antes
// de cerrar nada y corta las aplicaciones OAuth de u y de ellas. Devuelve esas organizaciones, sus agentes (obedecen a sus
// dueñas) y los proyectos que hay que esconder ahora.
func (s *Service) orphaned(ctx context.Context, c Caller, u store.User, h *suspensionHidden) (orgs []store.Organization, agents []store.User, show []store.Project, err error) {
	all := cutEverywhere(ctx)
	if orgs, err = s.q.ListSoleOwnedOrgs(all, u.ID); err != nil {
		return nil, nil, nil, err
	}
	owned := make([]uuid.UUID, len(orgs))
	for i, o := range orgs {
		owned[i] = o.ID
		if !slices.Contains(h.Closed, o.ID) {
			h.Closed = append(h.Closed, o.ID)
		}
	}
	if agents, err = s.q.ListAgentsOfOrgs(all, owned); err != nil {
		return nil, nil, nil, err
	}
	for _, a := range agents {
		if !a.DisabledAt.Valid && !slices.Contains(h.Agents, a.Handle) {
			h.Agents = append(h.Agents, a.Handle)
		}
	}
	for _, o := range orgs {
		if !o.Private && !slices.Contains(h.Orgs, o.ID) {
			h.Orgs = append(h.Orgs, o.ID)
		}
		projects, err := s.q.ListProjects(all, o.ID)
		if err != nil {
			return nil, nil, nil, err
		}
		for _, p := range projects {
			if p.Visibility != authz.VisPrivate {
				if h.Projects == nil {
					h.Projects = map[uuid.UUID]string{}
				}
				if _, ok := h.Projects[p.ID]; !ok {
					h.Projects[p.ID] = p.Visibility
				}
				show = append(show, p)
			}
		}
	}
	raw, err := json.Marshal(*h)
	if err != nil {
		return nil, nil, nil, err
	}
	err = s.tx(all, nil, func(q *store.Queries) error {
		if err := q.SetSuspensionHidden(all, store.SetSuspensionHiddenParams{UserID: u.ID, Hidden: raw}); err != nil {
			return err
		}
		// Las aplicaciones de la persona y de esas organizaciones: se revoca lo que otras personas les dieron. Mientras dure la
		// suspensión tampoco se autorizan (oauth.sql).
		grants, err := q.CortarAutorizacionesDeApps(all, store.CortarAutorizacionesDeAppsParams{Revoker: &c.Actor.ID, Reason: "cuenta suspendida", UserID: u.ID, Orgs: owned}) // idioma: no (se guarda y va a la auditoría)
		if err != nil {
			return err
		}
		if err := q.CortarCodigosDeApps(all, store.CortarCodigosDeAppsParams{UserID: u.ID, Orgs: owned}); err != nil {
			return err
		}
		if err := q.CortarDispositivosDeApps(all, store.CortarDispositivosDeAppsParams{UserID: u.ID, Orgs: owned}); err != nil {
			return err
		}
		if len(grants) == 0 {
			return nil
		}
		if err := q.CortarTokensDeAutorizaciones(all, grants); err != nil {
			return err
		}
		return audit.Write(all, q, audit.Event{Action: audit.OAuthGrantRevoked, ResourceKind: "user", ResourceID: u.Handle, IP: c.IP,
			Detail: map[string]any{"motivo": "cuenta suspendida", "autorizaciones_de_sus_aplicaciones": len(grants)}}.By(c.Actor)) // idioma: no (se guarda y va a la auditoría)
	})
	return orgs, agents, show, err
}

// rehome reparte lo escondido antes de levantar la suspensión de u. Si u vuelve a estar activa, sus organizaciones tienen otra
// vez dueña: lo que escondieron otras suspensiones pasa a h y vuelve como estaba. Si ya estaba desactivada antes de
// suspenderla, sigue sin ser dueña utilizable: lo de una organización con otra dueña suspendida pasa a esa suspensión y no se
// publica todavía. Queda guardado, así que repetir el levantamiento lo termina.
func (s *Service) rehome(ctx context.Context, u store.User, h *suspensionHidden) error {
	all := cutEverywhere(ctx)
	return s.tx(all, nil, func(q *store.Queries) error {
		ids, err := q.ListOwnedOrgIDs(all, u.ID)
		if err != nil || len(ids) == 0 {
			return err
		}
		others, err := q.LockOtherSuspensions(all, u.ID)
		if err != nil {
			return err
		}
		for _, o := range others {
			var theirs suspensionHidden
			if err := json.Unmarshal(o.Hidden, &theirs); err != nil {
				return err
			}
			if !h.WasDisabled {
				err = transfer(all, q, &theirs, h, ids)
			} else {
				var owned []uuid.UUID
				if owned, err = q.ListOwnedOrgIDs(all, o.UserID); err != nil {
					return err
				}
				shared := slices.DeleteFunc(owned, func(id uuid.UUID) bool { return !slices.Contains(ids, id) })
				err = transfer(all, q, h, &theirs, shared)
			}
			if err != nil {
				return err
			}
			raw, err := json.Marshal(theirs)
			if err != nil {
				return err
			}
			if err := q.SetSuspensionHidden(all, store.SetSuspensionHiddenParams{UserID: o.UserID, Hidden: raw}); err != nil {
				return err
			}
		}
		raw, err := json.Marshal(*h)
		if err != nil {
			return err
		}
		return q.SetSuspensionHidden(all, store.SetSuspensionHiddenParams{UserID: u.ID, Hidden: raw})
	})
}

// transfer pasa de una suspensión a otra lo escondido de esas organizaciones: ellas, sus proyectos y sus agentes.
func transfer(ctx context.Context, q *store.Queries, from, to *suspensionHidden, orgs []uuid.UUID) error {
	move := func(src, dst []uuid.UUID) (left, out []uuid.UUID) {
		for _, id := range src {
			if !slices.Contains(orgs, id) {
				left = append(left, id)
			} else if !slices.Contains(dst, id) {
				dst = append(dst, id)
			}
		}
		return left, dst
	}
	from.Orgs, to.Orgs = move(from.Orgs, to.Orgs)
	from.Closed, to.Closed = move(from.Closed, to.Closed)
	for id, was := range from.Projects {
		p, err := q.GetProjectByID(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if !slices.Contains(orgs, p.OrgID) {
			continue
		}
		if to.Projects == nil {
			to.Projects = map[uuid.UUID]string{}
		}
		if _, ok := to.Projects[id]; !ok {
			to.Projects[id] = was
		}
		delete(from.Projects, id)
	}
	var kept []string
	for _, name := range from.Agents {
		a, err := q.GetUserByHandle(ctx, name)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err == nil && a.ResponsibleOrgID != nil && slices.Contains(orgs, *a.ResponsibleOrgID) {
			if !slices.Contains(to.Agents, name) {
				to.Agents = append(to.Agents, name)
			}
			continue
		}
		kept = append(kept, name)
	}
	from.Agents = kept
	return nil
}

// closeWaits son las esperas entre las vueltas sobre los proyectos que no se dejaron cerrar.
var closeWaits = []time.Duration{time.Second, 3 * time.Second}

// closeAll pone en privado todos los proyectos, aunque alguno falle, y vuelve sobre los que faltan. Devuelve los que siguen sin
// cerrar y el último error.
func (s *Service) closeAll(ctx context.Context, c Caller, pending []store.Project) (left []store.Project, last error) {
	var jigHung bool // con jig colgado se espera una vez, no una por proyecto: lo demás queda apuntado
	for try := 0; ; try++ {
		left = nil
		for _, p := range pending {
			if _, err := s.setVisibility(ctx, c, p, authz.VisPrivate, &jigHung, nil); err != nil && KindOf(err) != KindNotFound {
				left, last = append(left, p), err
			}
		}
		if len(left) == 0 {
			return nil, nil
		}
		if try == len(closeWaits) {
			return left, last
		}
		time.Sleep(closeWaits[try])
		pending = left
	}
}

// Unsuspend levanta la suspensión y devuelve lo que cambió. Lo que alguien haya cambiado después se respeta.
func (s *Service) Unsuspend(ctx context.Context, c Caller, handle string) (store.User, error) {
	if err := s.mustAdmin(ctx, c, "cuentas"); err != nil {
		return store.User{}, err
	}
	u, err := s.userByHandle(ctx, handle)
	if err != nil {
		return u, err
	}
	h, _, found, err := s.suspension(ctx, u.ID)
	if err != nil {
		return u, err
	}
	if !found {
		return u, errCon1(KindConflict, textos.OrgGNoSuspendida, u.Handle)
	}
	if err := s.rehome(ctx, u, &h); err != nil {
		return u, err
	}
	for _, id := range h.Orgs { // antes que sus proyectos: una organización privada no admite proyectos públicos
		o, err := s.q.GetOrg(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return u, err
		}
		if o.Private {
			if err := s.forceOrgPrivate(ctx, c, o, false); err != nil {
				return u, err
			}
		}
	}
	// Una copia vuelve después de su original: se dan vueltas mientras alguna suba. La que ya no puede (su original dejó de ser
	// público) se queda privada.
	hidden := maps.Clone(h.Projects)
	for again := true; again; {
		again = false
		for id, was := range hidden {
			p, err := s.q.GetProjectByID(ctx, id)
			if errors.Is(err, pgx.ErrNoRows) {
				delete(hidden, id)
				continue
			}
			if err != nil {
				return u, err
			}
			if p.Visibility == authz.VisPrivate {
				_, err = s.restore(ctx, c, p, was)
				if errors.Is(err, errAboveOrigin) || errors.Is(err, errModerationHidden) || errors.Is(err, errAboveRule) || isInDoubt(err) { // se queda privado
					continue
				}
				if err != nil {
					return u, err
				}
			}
			delete(hidden, id)
			again = true
		}
	}
	if err := s.restoreOutgoing(ctx, h); err != nil {
		return u, err
	}
	back := h.Agents
	if !h.WasDisabled {
		back = append([]string{u.Handle}, back...)
	}
	// Se mira antes de borrar la suspensión: si una cuenta no se puede leer, queda apuntada y se puede repetir.
	var disabled []string
	for _, name := range back {
		who, err := s.userByHandle(ctx, name)
		if KindOf(err) == KindNotFound {
			continue
		}
		if err != nil {
			return u, err
		}
		if who.DisabledAt.Valid {
			disabled = append(disabled, name)
		}
	}
	err = s.tx(ctx, nil, func(q *store.Queries) error {
		if err := q.DeleteSuspension(ctx, u.ID); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{Action: audit.UserUnsuspended, ResourceKind: "user", ResourceID: u.Handle, IP: c.IP}.By(c.Actor))
	})
	if err != nil {
		return u, err
	}
	for _, name := range disabled {
		if _, err := s.setDisabled(ctx, c, name, false); err != nil {
			return u, err
		}
	}
	return u, nil
}

// forceOrgPrivate cambia la visibilidad de una organización sin las comprobaciones de su dueño (SetOrgPrivate): la
// suspensión ya escondió sus proyectos.
func (s *Service) forceOrgPrivate(ctx context.Context, c Caller, o store.Organization, private bool) error {
	return s.tx(ctx, &o.ID, func(q *store.Queries) error {
		if err := q.SetOrgPrivate(ctx, store.SetOrgPrivateParams{ID: o.ID, Private: private}); err != nil {
			return err
		}
		action := audit.OrgMadePublic
		if private {
			action = audit.OrgMadePrivate
		}
		return audit.Write(ctx, q, audit.Event{OrgID: &o.ID, Action: action, ResourceKind: "org", ResourceID: o.Slug, IP: c.IP}.By(c.Actor))
	})
}
