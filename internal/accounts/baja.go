package accounts

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/candado"
	"jighub/internal/idioma"
	"jighub/internal/miembros"
	"jighub/internal/purgados"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Borrar la propia cuenta (docs/CUENTAS-Y-PERMISOS.md, «Tus datos y borrar la cuenta»). La fila de la cuenta se queda sin datos
// personales y con un nombre «cuenta-borrada-…», para que lo escrito en proyectos ajenos siga teniendo autor; todo lo que sirve
// para entrar o actuar se borra o se revoca.

// DeletedHandlePrefix empieza el nombre que queda en una cuenta borrada. Nadie puede elegir uno así.
const DeletedHandlePrefix = "cuenta-borrada" // idioma: no, es un nombre de cuenta

var closingDisabled = textos.OrgBErrDesactivadaNoBorrar

// ClosingBlocker es algo que la persona tiene que resolver antes. Href vacío: no hay pantalla a la que ir. Msg y Label van en
// el idioma de quien pidió el plan.
type ClosingBlocker struct {
	Msg, Href, Label string
	say              func(context.Context) string // Msg en el idioma de ctx
}

func closingBlocker(ctx context.Context, href, label string, say func(context.Context) string) ClosingBlocker {
	return ClosingBlocker{Msg: say(ctx), Href: href, Label: label, say: say}
}

// ClosingProject es un proyecto que desaparece con la cuenta.
type ClosingProject struct {
	Project store.Project
	Name    string   // org/proyecto
	Others  int      // otras personas con acceso directo, que lo pierden
	Also    []string // otras organizaciones suyas donde está registrado el mismo proyecto de jig: también desaparece de ellas
}

// ClosingPlan es lo que pasará si la persona borra su cuenta.
type ClosingPlan struct {
	Handle   string
	Blockers []ClosingBlocker
	Projects []ClosingProject
	Orgs     []store.Organization // las que se quedan vacías
	Leaves   []string             // las que siguen sin ella
	Agents   []string
	Counts   store.BajaRecuentoRow
}

// ClosingInput es lo que la persona confirmó.
type ClosingInput struct {
	Typed       string             // su nombre de usuario, escrito
	Delete      map[uuid.UUID]bool // proyectos que marcó para borrar
	InstanceOrg uuid.UUID          // la organización de la instalación: no se vacía
	// CheckProject se pregunta por todos antes de borrar el primero: con un error no se borra ninguno. nil: no se comprueba.
	CheckProject func(context.Context, store.Project) error
	// DeleteProject borra un proyecto por el camino de siempre (jig primero).
	DeleteProject func(context.Context, store.Project) error
	// Farewell es el aviso a la dirección que tenía la cuenta; nil: no se avisa.
	Farewell *Farewell
}

// Farewell es el aviso de que la cuenta se borró. Queda en la cola de correo (security_mails) en la misma transacción que
// el borrado: se reintenta una semana hasta que sale, y al salir se olvida la dirección.
type Farewell struct{ Subject, Body, Href string }

// Closed es lo que quedó hecho.
type Closed struct {
	Handle   string // el nombre que queda en lo que escribió
	Projects int
	Runners  []uuid.UUID // hay que avisar a jigd de estos
}

type closing struct {
	user    store.User
	orgs    []store.Organization
	agents  []store.User // suyos y de las organizaciones que se vacían
	ids     []uuid.UUID  // la persona y esos agentes
	orgIDs  []uuid.UUID
	members []store.BajaMembresiasRow
}

func crossOrg(ctx context.Context) context.Context {
	return rls.Maintenance(ctx, "borrar una cuenta toca todas las organizaciones donde estuvo; cada consulta filtra por sus ids") // idioma: no
}

func (s *Service) closingOf(ctx context.Context, q *store.Queries, id uuid.UUID) (closing, error) {
	var out closing
	var err error
	if out.user, err = q.GetUser(ctx, id); err != nil {
		return out, err
	}
	if out.orgs, err = q.BajaOrgsPropias(ctx, id); err != nil {
		return out, err
	}
	out.orgIDs = []uuid.UUID{}
	for _, o := range out.orgs {
		out.orgIDs = append(out.orgIDs, o.ID)
	}
	if out.agents, err = q.ListAgentsOfUser(ctx, &id); err != nil {
		return out, err
	}
	ofOrgs, err := q.BajaAgentesDeOrgs(ctx, out.orgIDs)
	if err != nil {
		return out, err
	}
	out.agents = append(out.agents, ofOrgs...)
	out.ids = []uuid.UUID{id}
	for _, a := range out.agents {
		out.ids = append(out.ids, a.ID)
	}
	out.members, err = q.BajaMembresias(ctx, id)
	return out, err
}

// blockers son los motivos por los que la cuenta todavía no se puede borrar.
func (s *Service) blockers(ctx context.Context, q *store.Queries, cl closing, instanceOrg uuid.UUID) ([]ClosingBlocker, error) {
	var out []ClosingBlocker
	if cl.user.IsInstanceAdmin {
		err := lastAdminGuard(ctx, q, cl.user.ID, "borrar")
		if KindOf(err) == KindConflict {
			guard := err
			out = append(out, closingBlocker(ctx, "/admin/cuentas", textos.OrgBCuentasInstalacion.T(ctx), func(ctx context.Context) string { return idioma.Mensaje(ctx, guard) }))
		} else if err != nil {
			return nil, err
		}
	}
	for _, o := range cl.orgs {
		others, err := q.BajaOtrasPersonas(ctx, store.BajaOtrasPersonasParams{OrgID: o.ID, UserID: cl.user.ID})
		if err != nil {
			return nil, err
		}
		members := "/orgs/" + o.Slug + "/miembros"
		switch {
		case others > 0:
			out = append(out, closingBlocker(ctx, members, textos.OrgBMiembrosDe.T(ctx, o.Slug), func(ctx context.Context) string { return textos.OrgBUnicaDuena.T(ctx, o.Slug) }))
		case o.ID == instanceOrg:
			out = append(out, closingBlocker(ctx, members, textos.OrgBMiembrosDe.T(ctx, o.Slug), func(ctx context.Context) string { return textos.OrgBOrgDeInstalacion.T(ctx, o.Slug) }))
		}
		paid, err := q.BajaPlanDePago(ctx, o.ID)
		if err != nil {
			return nil, err
		}
		if paid {
			out = append(out, closingBlocker(ctx, "/orgs/"+o.Slug+"/facturacion", textos.OrgBFacturacionDe.T(ctx, o.Slug), func(ctx context.Context) string { return textos.OrgBPlanDePago.T(ctx, o.Slug) }))
		}
	}
	waiting, err := q.BajaPropuestasEsperando(ctx, store.BajaPropuestasEsperandoParams{Ids: cl.ids, Orgs: cl.orgIDs})
	if err != nil {
		return nil, err
	}
	if waiting > 0 {
		out = append(out, closingBlocker(ctx, "", "", textos.OrgBPropuestaEsperando.T))
	}
	busy, err := q.BajaImportacionesEnMarcha(ctx, store.BajaImportacionesEnMarchaParams{UserID: cl.user.ID, Orgs: cl.orgIDs})
	if err != nil {
		return nil, err
	}
	if busy > 0 {
		out = append(out, closingBlocker(ctx, "", "", textos.OrgBImportacionSinTerminar.T))
	}
	return out, nil
}

// PlanClosing dice qué pasará al borrar la cuenta de quien lo pide.
func (s *Service) PlanClosing(ctx context.Context, c Caller, instanceOrg uuid.UUID) (ClosingPlan, error) {
	if !c.Actor.IsHuman() {
		return ClosingPlan{}, s.denied(ctx, c, nil, "account.delete", "user", c.Actor.Handle)
	}
	ctx = crossOrg(ctx)
	cl, err := s.closingOf(ctx, s.q, c.Actor.ID)
	if err != nil {
		return ClosingPlan{}, err
	}
	p := ClosingPlan{Handle: cl.user.Handle, Orgs: cl.orgs}
	if p.Blockers, err = s.blockers(ctx, s.q, cl, instanceOrg); err != nil {
		return p, err
	}
	closed := map[uuid.UUID]bool{}
	for _, o := range cl.orgs {
		closed[o.ID] = true
		projects, err := s.q.ListProjects(ctx, o.ID)
		if err != nil {
			return p, err
		}
		for _, pr := range projects {
			others, err := s.q.BajaPersonasConAcceso(ctx, store.BajaPersonasConAccesoParams{ProjectID: pr.ID, Ids: cl.ids})
			if err != nil {
				return p, err
			}
			item := ClosingProject{Project: pr, Name: o.Slug + "/" + pr.Slug, Others: int(others)}
			same, err := s.q.ListProjectsByJigdName(ctx, pr.JigdProject)
			if err != nil {
				return p, err
			}
			for _, row := range same {
				for _, m := range cl.members { // solo las suyas: de las ajenas no se dice nada
					if m.ID == row.OrgID && !closed[row.OrgID] {
						item.Also = append(item.Also, m.Slug+"/"+row.Slug)
					}
				}
			}
			p.Projects = append(p.Projects, item)
		}
	}
	for _, m := range cl.members {
		if !closed[m.ID] {
			p.Leaves = append(p.Leaves, m.Slug)
		}
	}
	for _, a := range cl.agents {
		p.Agents = append(p.Agents, a.Handle)
	}
	p.Counts, err = s.q.BajaRecuento(ctx, store.BajaRecuentoParams{UserID: c.Actor.ID, Ids: cl.ids})
	return p, err
}

// CloseAccount borra la cuenta de quien lo pide. Primero los proyectos marcados (jig no entra en la transacción: si uno falla,
// la cuenta sigue y repetir lo termina) y después todo lo demás en una sola transacción.
func (s *Service) CloseAccount(ctx context.Context, c Caller, in ClosingInput) (Closed, error) {
	var done Closed
	var stopped []uuid.UUID
	plan, err := s.PlanClosing(ctx, c, in.InstanceOrg)
	if err != nil {
		return done, err
	}
	if len(plan.Blockers) > 0 {
		return done, errVisto(KindConflict, plan.Blockers[0].say)
	}
	if typed := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(in.Typed)), "@"); typed != plan.Handle {
		return done, errCon1(KindInvalid, textos.OrgBErrEscribeUsuario, plan.Handle)
	}
	for _, p := range plan.Projects {
		if !in.Delete[p.Project.ID] {
			return done, errCon1(KindInvalid, textos.OrgBErrMarcaProyecto, p.Name)
		}
	}
	if in.CheckProject != nil {
		for _, p := range plan.Projects {
			if err := in.CheckProject(ctx, p.Project); err != nil {
				return done, err
			}
		}
	}
	ctx = context.WithoutCancel(ctx) // cerrar la pestaña no deja la cuenta a medio borrar
	var ids []uuid.UUID              // la persona y sus agentes, mientras se borran los proyectos
	if len(plan.Projects) > 0 {
		cl, err := s.closingOf(crossOrg(ctx), s.q, c.Actor.ID)
		if err != nil {
			return done, err
		}
		ids = cl.ids
	}
	for _, p := range plan.Projects {
		if in.DeleteProject == nil {
			return done, errFijo(KindConflict, textos.OrgBErrNoBorrarProyectos)
		}
		// Borrar proyectos tarda: si entretanto la desactivan o la suspenden, no se borra ni uno más.
		if ok, err := Active(ctx, s.q, c.Actor.ID); err != nil {
			return done, err
		} else if !ok {
			return done, errFijo(KindConflict, closingDisabled)
		}
		had, err := s.q.BajaImagenesQueTiene(crossOrg(ctx), ids)
		if err != nil {
			return done, err
		}
		if err := in.DeleteProject(ctx, p.Project); err != nil {
			return done, err
		}
		done.Projects++
		// Aquí y no al final: si la cuenta no llega a borrarse, estas ya no están y al repetirlo no se verían.
		if err := s.noteImagesGone(crossOrg(ctx), ids, had); err != nil {
			return done, err
		}
	}

	all := crossOrg(ctx)
	err = s.tx(all, nil, func(q *store.Queries) error {
		// En el orden de siempre: el cerrojo de acceso de sus cuentas, las organizaciones y después las filas.
		if err := lockOut(all, q, c.Actor.ID); err != nil {
			return err
		}
		if _, err := q.BajaBloquearOrgs(all, c.Actor.ID); err != nil {
			return err
		}
		// Las filas de quienes administran la instalación, antes que la propia y en su orden: dos que se van a la vez no se
		// abrazan en lastAdminGuard.
		if u, err := q.GetUser(all, c.Actor.ID); err != nil {
			return err
		} else if u.IsInstanceAdmin {
			if _, err := q.LockActiveInstanceAdmins(all); err != nil {
				return err
			}
		}
		locked, err := q.BajaBloquearCuenta(all, c.Actor.ID)
		if err != nil {
			return err
		}
		if locked.DeletedAt.Valid {
			return errFijo(KindConflict, textos.OrgBErrYaBorrada)
		}
		// Desactivada o suspendida mientras se borraban los proyectos: anonimizarla liberaría su correo y sus entradas.
		if locked.DisabledAt.Valid {
			return errFijo(KindConflict, closingDisabled)
		}
		cl, err := s.closingOf(all, q, c.Actor.ID)
		if err != nil {
			return err
		}
		// Con el cerrojo de cada propuesta abierta: ni se une ni recibe otra versión mientras la cuenta se borra. Se toma antes
		// de mirar los impedimentos, para ver lo que una unión dejara esperando a jig.
		open, err := q.BajaPropuestasAbiertas(all, cl.ids)
		if err != nil {
			return err
		}
		for _, id := range open {
			free, err := q.BajaCerrojo(all, candado.Propuesta(candado.VersionDePropuesta(id)))
			if err != nil {
				return err
			}
			if !free {
				return errFijo(KindConflict, textos.OrgBErrPropuestaUniendo)
			}
		}
		if b, err := s.blockers(all, q, cl, in.InstanceOrg); err != nil {
			return err
		} else if len(b) > 0 {
			return errVisto(KindConflict, b[0].say)
		}
		// Solo se vacía lo que la pantalla enseñó: si otra dueña se fue entretanto, se vuelve a revisar.
		shown := map[uuid.UUID]bool{}
		for _, o := range plan.Orgs {
			shown[o.ID] = true
		}
		closed := map[uuid.UUID]bool{}
		for _, o := range cl.orgs {
			if !shown[o.ID] {
				return errCon1(KindConflict, textos.OrgBErrAhoraUnica, o.Slug)
			}
			closed[o.ID] = true
			if left, err := q.ListProjects(all, o.ID); err != nil {
				return err
			} else if len(left) > 0 {
				return errCon1(KindConflict, textos.OrgBErrProyectoNuevo, o.Slug)
			}
		}
		// Lo del directorio, antes de que se borre su ficha y su correo.
		if err := q.BajaEnlacesDeDirectorio(all, c.Actor.ID); err != nil {
			return err
		}
		if err := q.BajaHuellasDeDirectorio(all, c.Actor.ID); err != nil {
			return err
		}
		if err := q.BajaMarcas(all, c.Actor.ID); err != nil {
			return err
		}
		// El corte común a salir, ser desactivada y borrar la cuenta (cortar.go); después, lo que solo pasa al borrarla.
		cut, err := RevokeAccess(all, q, Cut{User: c.Actor.ID, By: &c.Actor.ID, Reason: "cuenta borrada", Stop: StoppedDeleted}) // idioma: no, se guarda
		if err != nil {
			return err
		}
		stopped = cut.Runs
		done.Runners, err = q.BajaRevocarRunners(all, store.BajaRevocarRunnersParams{UserID: c.Actor.ID, Ids: cl.ids, Orgs: cl.orgIDs})
		if err != nil {
			return err
		}
		done.Runners = append(done.Runners, cut.Runners...)
		if err := q.BajaAccesos(all, store.BajaAccesosParams{UserID: c.Actor.ID, Ids: cl.ids, Orgs: cl.orgIDs, Runners: done.Runners}); err != nil {
			return err
		}
		images, err := q.BajaImagenes(all, cl.ids)
		if err != nil {
			return err
		}
		if err := q.BajaPreferencias(all, store.BajaPreferenciasParams{Ids: cl.ids, Orgs: cl.orgIDs}); err != nil {
			return err
		}
		// Reacciones, votos y lo que dejó esperando (baja_resto.sql).
		if err := q.BajaResto(all, store.BajaRestoParams{Ids: cl.ids, Orgs: cl.orgIDs}); err != nil {
			return err
		}
		// Antes de salir: las dueñas de las organizaciones que siguen revisan los webhooks que creó.
		if err := miembros.Baja(all, q, c.Actor.ID, cl.orgIDs); err != nil {
			return err
		}
		if err := q.BajaPertenencias(all, store.BajaPertenenciasParams{Ids: cl.ids, Orgs: cl.orgIDs}); err != nil {
			return err
		}
		// Sus archivos subidos a propuestas salen del disco: desde ahora no los pagaría nadie.
		if err := q.BajaPropuestas(all, cl.ids); err != nil {
			return err
		}
		for i, u := range append([]store.User{cl.user}, cl.agents...) {
			name := DeletedHandlePrefix + "-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:10]
			if i == 0 {
				done.Handle = name
			}
			if err := q.BajaFirmas(all, store.BajaFirmasParams{UserID: u.ID, Nuevo: name}); err != nil {
				return err
			}
			if err := q.BajaRestoFirmas(all, store.BajaRestoFirmasParams{UserID: u.ID, Nuevo: name}); err != nil {
				return err
			}
			if err := q.BajaAnonimizarCuenta(all, store.BajaAnonimizarCuentaParams{UserID: u.ID, Nuevo: name}); err != nil {
				return err
			}
		}
		if err := q.BajaCorreos(all, cl.ids); err != nil {
			return err
		}
		// Después de BajaCorreos, que vacía la cola de la cuenta.
		if f := in.Farewell; f != nil && cl.user.Email != nil && *cl.user.Email != "" {
			if err := q.InsertSecurityMail(all, store.InsertSecurityMailParams{UserID: c.Actor.ID, Address: *cl.user.Email, Subject: f.Subject, Body: f.Body, Href: f.Href}); err != nil {
				return err
			}
		}
		for _, o := range cl.orgs {
			if err := q.BajaVaciarOrganizacion(all, o.ID); err != nil {
				return err
			}
		}
		if err := q.BajaNombreDelEspacio(all, c.Actor.ID); err != nil {
			return err
		}
		if err := q.BajaPasarEspacios(all, c.Actor.ID); err != nil {
			return err
		}
		// Lo que ven las dueñas de donde estaba: que salió. Sin el nombre que tenía.
		actor := c.Actor
		actor.Handle = done.Handle
		for _, m := range cl.members {
			if closed[m.ID] {
				continue
			}
			org := m.ID
			if err := audit.Write(all, q, audit.Event{OrgID: &org, Action: audit.MemberRemoved, ResourceKind: "user", ResourceID: done.Handle, IP: c.IP,
				Detail: map[string]any{"rol": m.Role, "motivo": "cuenta borrada"}}.By(actor)); err != nil { // idioma: no, auditoría
				return err
			}
		}
		if err := audit.Write(all, q, audit.Event{Action: audit.AccountDeleted, ResourceKind: "user", ResourceID: done.Handle, IP: c.IP,
			Detail: map[string]any{"proyectos_borrados": done.Projects, "organizaciones_vaciadas": len(cl.orgs), "agentes": len(cl.agents)}}.By(actor)); err != nil {
			return err
		}
		gone := make([]purgados.Entry, 0, len(images)+len(cl.ids))
		for _, img := range images {
			gone = append(gone, purgados.NewRow(purgados.Image, img.ProjectID, img.ID))
		}
		for _, id := range cl.ids { // la persona y sus agentes: un respaldo anterior no las deja entrar
			gone = append(gone, purgados.NewRow(purgados.Account, uuid.Nil, id))
		}
		return s.Purged.Record(all, q, gone...) // lo último antes de confirmar
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return done, errFijo(KindNotFound, textos.OrgBErrCuentaNoExiste)
	}
	if err == nil {
		s.stopRuns(ctx, stopped)
	}
	return done, err
}

// noteImagesGone anota en la lista de lo eliminado las imágenes de had que la cuenta ya no tiene: se las llevó el borrado de
// un proyecto. Las que otra persona subió a ese proyecto no se anotan: son del borrado del proyecto, no de la baja.
func (s *Service) noteImagesGone(ctx context.Context, ids []uuid.UUID, had []store.BajaImagenesQueTieneRow) error {
	if len(had) == 0 {
		return nil
	}
	left, err := s.q.BajaImagenesQueTiene(ctx, ids)
	if err != nil {
		return err
	}
	still := map[uuid.UUID]bool{}
	for _, img := range left {
		still[img.ID] = true
	}
	var gone []purgados.Entry
	for _, img := range had {
		if !still[img.ID] {
			gone = append(gone, purgados.NewRow(purgados.Image, img.ProjectID, img.ID))
		}
	}
	if len(gone) == 0 {
		return nil
	}
	return s.tx(ctx, nil, func(q *store.Queries) error { return s.Purged.Record(ctx, q, gone...) })
}
