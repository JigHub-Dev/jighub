package community

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/jigd"
	"jighub/internal/nombres"
	"jighub/internal/quota"
	"jighub/internal/reservas"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Un derivado es siempre una copia real de jig (`project_copy`, P6): `fork_state` = listo y `fork_via` = copia. Las columnas
// siguen admitiendo «pendiente» y «rodeo» de una primera versión sin P6, que ya no se usa.
const (
	ForkReady = "listo"
	ViaCopy   = "copia"
)

// ValidateDerive comprueba el nombre del derivado antes de tocar nada: un nombre de jig que ya existe no se registra.
func ValidateDerive(in DeriveInput) error {
	if err := validateShape(in); err != nil {
		return err
	}
	if slices.Contains(in.JigdProjects, in.jigName()) {
		return errJigTaken
	}
	return nil
}

var errStaysInOrg = userError("un proyecto que no es público solo se deriva dentro de su organización")

var errJigTaken = userError("ese nombre no está disponible: elige otro para el derivado")

func validateShape(in DeriveInput) error {
	if !nombres.ValidProject(in.slug()) || nombres.ReservedProject(in.slug()) {
		return userError("el nombre del proyecto usa letras minúsculas, números, punto, guion y guion bajo (hasta 61 caracteres)")
	}
	if in.Origin.OriginProjectID != nil && in.Origin.ID == *in.Origin.OriginProjectID {
		return ErrBadInput
	}
	return nil
}

// DeriveInput es lo que pide «Derivar».
type DeriveInput struct {
	Origin     store.Project
	OriginSlug string // org/slug del original, para mensajes
	Target     store.Organization
	Slug       string
	Name       string
	// OriginTx es el @N en que se corta; 0 = la punta cuando se copie.
	OriginTx int64
	// JigdName es el nombre en jig preferido; vacío usa el corto (en la nube lleva la organización delante). Si lo usa otro,
	// Fork elige uno distinto.
	JigdName string
	// JigdProjects son los nombres que ya usa jigd: el nombre del proyecto de jig es global.
	JigdProjects []string
	// By es quien deriva: queda como dueño del derivado. uuid.Nil: nadie.
	By uuid.UUID
	// Reservation es la plaza apartada en la organización destino (la pone Fork); nil comprueba la cuota al registrar.
	Reservation *reservas.Reservation
}

func (in DeriveInput) slug() string { return strings.TrimSpace(in.Slug) }

func (in DeriveInput) jigName() string {
	if in.JigdName != "" {
		return in.JigdName
	}
	return in.slug()
}

// Copier es lo que derivar necesita de jig. *jigd.Client lo cumple.
type Copier interface {
	CopyProject(ctx context.Context, in jigd.CopyInput) (jigd.Copied, error)
	ProjectInfo(ctx context.Context, project string) (jigd.Info, error)
}

// Fork deriva: aparta el nombre y la plaza en la organización destino, pide la copia a jig y la registra. Todo lo de la base
// corre con el contexto de la organización destino, sea cual sea el de la petición (el del origen); quien llama ya leyó el
// origen y comprobó los permisos en los dos lados. Una vez apartado, que la petición se cancele no corta el trabajo: o el
// derivado queda registrado o la reserva se suelta. Devuelve *quota.Exceeded si el plan del destino no admite otro proyecto.
func (s *Service) Fork(ctx context.Context, jc Copier, in DeriveInput, noNotes bool, agent string) (store.Project, error) {
	var none store.Project
	if err := validateShape(in); err != nil {
		return none, err
	}
	if name := strings.TrimSpace(in.Name); name != "" { // antes de que jig copie nada
		if err := accounts.CheckVisibleName(ctx, s.q, name, in.Target.Slug); err != nil {
			return none, err
		}
	}
	if in.By != uuid.Nil { // derivar es actuar en el origen y en el destino
		by, err := s.q.GetUser(ctx, in.By)
		if err != nil {
			return none, err
		}
		for _, org := range []uuid.UUID{in.Origin.OrgID, in.Target.ID} {
			if err := s.AgentReach(ctx, by, org); err != nil {
				return none, err
			}
		}
	}
	if authz.DiskFull() {
		return none, userError(authz.DiskFullMessage)
	}
	// Lo que no es público no sale de su organización. Lo impone la base; aquí se contesta antes de pedirle la copia a jig.
	if in.Origin.Visibility != authz.VisPublic && in.Origin.OrgID != in.Target.ID {
		return none, errStaysInOrg
	}
	res, err := reservas.TakeFree(ctx, s.pool, s.Quota, reservas.Request{Org: in.Target.ID, Slug: in.slug(), JigdProject: in.jigName(), By: in.By, Origin: &in.Origin.ID}, in.JigdProjects)
	if errors.Is(err, reservas.ErrCooling) {
		return none, userError(err.Error())
	}
	if errors.Is(err, reservas.ErrTaken) {
		return none, errJigTaken
	}
	if err != nil {
		return none, err
	}
	name := res.JigdProject
	in.JigdName = name
	work := context.WithoutCancel(rls.WithOrg(ctx, in.Target.ID))
	// El sitio que va a ocupar se aparta antes de pedir la copia, como al importar: dos a la vez no se quedan con el mismo hueco.
	// drop suelta la reserva tras una negativa. Si sustituía a un intento sin respuesta (Orphan), jig puede tener ya la copia (o
	// seguir haciéndola): la marca se guarda para recuperarla y no quemar el nombre.
	drop := func() {
		if res.Orphan {
			reservas.Abandon(work, s.pool, res)
		} else {
			reservas.Release(work, s.pool, res)
		}
	}
	if s.Space != nil {
		if err := s.Space.HoldCopy(work, in.Target.ID, res.ID, in.Origin.JigdProject); err != nil {
			drop()
			return none, err
		}
		defer func() { _ = s.Space.Unhold(work, res.ID) }()
	}

	var origin jigd.CopyOrigin
	if slices.Contains(in.JigdProjects, name) {
		found, ok := copyOf(work, jc, name, in.Origin.JigdProject)
		if !res.Orphan || !ok {
			drop()
			return none, errJigTaken
		}
		if (in.OriginTx > 0 && in.OriginTx != found.CutTx) || found.Notes == noNotes {
			reservas.Abandon(work, s.pool, res)
			return none, userError("un intento anterior dejó en jig una copia con otro corte o con otras notas: repite con el mismo corte y la misma opción de notas, o elige otro nombre")
		}
		origin = found
	} else {
		if err := s.Daily.Spend(work, in.By, res.ID); err != nil {
			drop()
			return none, err
		}
		copied, err := jc.CopyProject(work, jigd.CopyInput{Project: in.Origin.JigdProject, As: name, Until: uint64(max(in.OriginTx, 0)), NoNotes: noNotes, Agent: agent})
		var refused *jigd.Error
		switch {
		case err == nil:
			origin = copied.Origin
		case errors.As(err, &refused): // jig contestó que no: esta petición no escribió nada
			drop()
			_ = s.Daily.Refund(work, res.ID)
			return none, err
		default: // sin respuesta: la copia pudo hacerse igual
			found, ok := copyOf(work, jc, name, in.Origin.JigdProject)
			if !ok {
				reservas.Abandon(work, s.pool, res)
				return none, err
			}
			origin = found
		}
	}
	if origin.CutTx > 0 {
		in.OriginTx = origin.CutTx
	}
	in.Reservation, in.JigdProjects = &res, nil
	p, err := s.Derive(work, in)
	if err != nil {
		reservas.Abandon(work, s.pool, res)
		return none, err
	}
	return p, nil
}

// copyOf dice si jig tiene un proyecto `name` copiado de `from` y sin nada encima del corte, y su origen. Una copia en la que ya
// se trabajó no se recupera: tiene código que quien deriva no puede leer en el original y puede no ser la suya.
func copyOf(ctx context.Context, jc Copier, name, from string) (jigd.CopyOrigin, bool) {
	info, err := jc.ProjectInfo(ctx, name)
	if err != nil || info.Origin == nil || info.Origin.Project != from || info.Tip != uint64(info.Origin.CutTx) {
		return jigd.CopyOrigin{}, false
	}
	return *info.Origin, true
}

// Derive registra en jighub un derivado que jig ya copió (`project_copy`): un proyecto de otro dueño que recuerda de dónde viene
// y hasta qué @N es el mismo cambio. Nace privado: un derivado nunca es más visible que su origen, y quien lo hace lo abre después
// si el origen es público. ctx debe ver la organización destino.
func (s *Service) Derive(ctx context.Context, in DeriveInput) (store.Project, error) {
	if err := ValidateDerive(in); err != nil {
		return store.Project{}, err
	}
	slug := in.slug()
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = slug
	}
	var by *uuid.UUID
	if in.By != uuid.Nil {
		by = &in.By
	}
	taken := userError("ese nombre no está disponible en esa organización: elige otro")
	var out store.Project
	err := s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		// El cerrojo de acceso antes que nada: a quien pidió el derivado pueden estar sacándolo del destino.
		if err := accounts.LockAccess(ctx, q, []uuid.UUID{in.Target.ID}, nil, in.By); err != nil {
			return err
		}
		if in.Reservation != nil {
			if err := reservas.Claim(ctx, q, s.Quota, *in.Reservation); err != nil {
				return err
			}
		} else if err := s.Quota.Check(ctx, q, in.Target.ID, quota.Projects, 1); err != nil {
			return err
		}
		p, err := q.AdoptOrCreateProject(ctx, store.AdoptOrCreateProjectParams{OrgID: in.Target.ID, Slug: slug, Name: clip(name, 80), JigdProject: in.jigName(), Visibility: "private", CreatedBy: by})
		if errors.Is(err, pgx.ErrNoRows) {
			return taken
		}
		if err != nil {
			return err
		}
		if p.OriginProjectID != nil || p.ForkState != nil {
			return taken
		}
		if err := q.SetProjectOrigin(ctx, store.SetProjectOriginParams{ID: p.ID, OriginProjectID: &in.Origin.ID, OriginTx: txPtr(in.OriginTx), ForkState: ptr(ForkReady), ForkVia: ptr(ViaCopy)}); err != nil {
			return err
		}
		if out, err = q.GetProjectByID(ctx, p.ID); err != nil {
			return err
		}
		return ownDerived(ctx, q, in.Target.ID, out, by) // derivar.go
	})
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return store.Project{}, taken
	}
	if errors.As(err, &pg) && pg.ConstraintName == "jighub_copia_fuera" { // el original se restringió mientras jig copiaba
		return store.Project{}, errStaysInOrg
	}
	return out, err
}

// AdoptOrigin registra el origen de un proyecto que se copió fuera de jighub (con `jig project copy` o la API): jig lo cuenta en
// `origin` y jighub lo hace visible. No pisa un origen ya registrado ni acepta un proyecto como origen de sí mismo. Si la copia
// baja de visibilidad, el cierre de jig lo apunta la base en la misma escritura (jighub_apunta_cierre).
func (s *Service) AdoptOrigin(ctx context.Context, derived, origin store.Project, cutTx int64) error {
	if derived.OriginProjectID != nil || derived.ID == origin.ID {
		return nil
	}
	// Cerrar no depende de que quien pidió la página siga esperando.
	ctx = context.WithoutCancel(ctx)
	err := s.q.SetProjectOrigin(ctx, store.SetProjectOriginParams{ID: derived.ID, OriginProjectID: &origin.ID, OriginTx: txPtr(cutTx), ForkState: ptr(ForkReady), ForkVia: ptr(ViaCopy)})
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.ConstraintName != "jighub_copia_fuera" {
		if err == nil { // la base la baja si su original es menos visible
			s.auditLowered(ctx, derived, "es copia de un proyecto menos visible")
			s.avisarDerivado(ctx, origin, derived, authz.Anonymous()) // se copió fuera de jighub: no se sabe quién
		}
		return err
	}
	// Ya está copiado y no puede constar como derivado: se cierra donde quedó.
	n, err := s.q.SealCopy(ctx, derived.ID)
	if err != nil || n == 0 {
		return err
	}
	s.auditLowered(ctx, derived, "es copia de un proyecto que no es público de otra organización")
	return ErrSealed
}

// auditLowered anota en la organización de la copia la bajada de visibilidad que trajo registrar su origen; si no bajó, nada.
// No nombra el original: quien lee la auditoría de la copia puede no poder verlo.
func (s *Service) auditLowered(ctx context.Context, derived store.Project, why string) {
	if derived.Visibility == authz.VisPrivate {
		return
	}
	ctx = rls.WithOrg(ctx, derived.OrgID)
	now, err := s.q.GetProjectByID(ctx, derived.ID)
	if err != nil {
		slog.ErrorContext(ctx, "copias: no se pudo leer la visibilidad para la auditoría", "proyecto", derived.Slug, "error", err)
		return
	}
	if now.Visibility == derived.Visibility {
		return
	}
	audit.New(s.q).Log(ctx, audit.Event{OrgID: &derived.OrgID, ActorKind: "system", Action: audit.ProjectVisibility, ResourceKind: "project", ResourceID: derived.Slug,
		Detail: map[string]any{"antes": derived.Visibility, "después": now.Visibility, "porque": why}})
}

// ErrSealed dice que AdoptOrigin encontró una copia de algo no público en otra organización y la acaba de dejar privada: quien
// llama la quita también de lo público en jig.
var ErrSealed = errors.New("copia de algo que no es público en otra organización: queda privada")

// Origin lee el proyecto de origen de un derivado, esté en la organización que esté (nil si no es un derivado o el origen ya
// no existe). Solo devuelve la fila: quien llama decide con los permisos de la organización del origen si la enseña. Lo que no
// se puede ver se trata como lo que no existe.
func (s *Service) Origin(ctx context.Context, p store.Project) (*store.Project, *store.Organization, error) {
	if p.OriginProjectID == nil {
		return nil, nil, nil
	}
	return s.ProjectAcross(ctx, *p.OriginProjectID)
}

// ProjectAcross lee un proyecto de cualquier organización por su identificador: el origen de un derivado o la fuente de una
// propuesta entre proyectos, que la petición (fijada a otra organización) no vería. No autoriza nada.
func (s *Service) ProjectAcross(ctx context.Context, id uuid.UUID) (*store.Project, *store.Organization, error) {
	ctx = rls.Maintenance(ctx, "derivados: la fila de un proyecto enlazado con otro, por su identificador")
	o, err := s.q.GetProjectByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	org, err := s.q.GetOrg(ctx, o.OrgID)
	if err != nil {
		return nil, nil, err
	}
	return &o, &org, nil
}

// MaxForksListed es cuántos derivados se leen de una vez (el LIMIT de ListForksAcrossOrgs).
const MaxForksListed = 200

// ForksAcross son los derivados de p en cualquier organización, entre los públicos y los que viewer (uuid.Nil: nadie) alcanza
// por pertenencia o rol. No autoriza: quien llama filtra con authz en la organización de cada uno.
func (s *Service) ForksAcross(ctx context.Context, p uuid.UUID, viewer uuid.UUID) ([]store.ListForksAcrossOrgsRow, error) {
	return s.ForksBefore(ctx, p, viewer, time.Time{}, uuid.Nil)
}

// ForksBefore es ForksAcross desde donde se quedó la página anterior: los que van detrás de (at, id), del más nuevo al más
// viejo. Con at cero, desde el principio.
func (s *Service) ForksBefore(ctx context.Context, p uuid.UUID, viewer uuid.UUID, at time.Time, id uuid.UUID) ([]store.ListForksAcrossOrgsRow, error) {
	arg := store.ListForksAcrossOrgsParams{OriginID: p}
	if viewer != uuid.Nil {
		arg.Viewer = &viewer
	}
	if !at.IsZero() {
		arg.BeforeAt, arg.BeforeID = pgtype.Timestamptz{Time: at, Valid: true}, &id
	}
	return s.listForks(ctx, arg)
}

// ForksOfMember son los derivados de p donde viewer pertenece a la organización o tiene rol, del más nuevo al más viejo: los
// públicos de otros no le ocupan la página.
func (s *Service) ForksOfMember(ctx context.Context, p, viewer uuid.UUID) ([]store.ListForksAcrossOrgsRow, error) {
	return s.listForks(ctx, store.ListForksAcrossOrgsParams{OriginID: p, Viewer: &viewer, MembersOnly: true})
}

func (s *Service) listForks(ctx context.Context, arg store.ListForksAcrossOrgsParams) ([]store.ListForksAcrossOrgsRow, error) {
	ctx = rls.Maintenance(ctx, "derivados: los de otras organizaciones que son públicos o de la cuenta")
	return s.q.ListForksAcrossOrgs(ctx, arg)
}

func (s *Service) inTx(ctx context.Context, f func(ctx context.Context, q *store.Queries) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	in, end := db.WithTx(ctx, tx)
	defer end()
	if err := f(in, store.New(tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func ptr[T any](v T) *T { return &v }

func txPtr(n int64) *int64 {
	if n <= 0 {
		return nil
	}
	return &n
}
