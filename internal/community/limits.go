package community

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Límites de interacción temporales de un proyecto (COMUNIDAD §6.8). Durante el plazo, quien no es del proyecto y cae en la categoría
// elegida no puede comentar, proponer, abrir discusiones ni destacar. Reportar nunca se limita: es la salida de quien ve un abuso.
const (
	LimitNoLands     = "sin-lands"       // quien nunca entró un cambio al tronco del proyecto
	LimitNewcomers   = "recien-llegados" // cuenta de menos de N días o con reputación «nuevo»
	LimitMembersOnly = "miembros"        // solo quien tiene un rol en el proyecto
)

// LimitKind es una categoría de límite, tal como se ofrece en el formulario.
type LimitKind struct{ Key, Label, Help string }

// limitKindTexts son el nombre y la ayuda de cada categoría.
var limitKindTexts = map[string][2]idioma.Texto{
	LimitNoLands:     {textos.ComunidadDominioLimiteSinCambios, textos.ComunidadDominioLimiteSinCambiosAyuda},
	LimitNewcomers:   {textos.ComunidadDominioLimiteRecientes, textos.ComunidadDominioLimiteRecientesAyuda},
	LimitMembersOnly: {textos.ComunidadDominioLimiteMiembros, textos.ComunidadDominioLimiteMiembrosAyuda},
}

func limitKind(key string) LimitKind {
	t := limitKindTexts[key]
	return LimitKind{key, t[0].En(idioma.ES), t[1].En(idioma.ES)}
}

// LimitKinds, en el orden en que se ofrecen. Label y Help van en español; LabelIn y HelpIn, en el idioma de quien mira.
var LimitKinds = []LimitKind{limitKind(LimitNoLands), limitKind(LimitNewcomers), limitKind(LimitMembersOnly)}

// LabelIn es Label en el idioma de ctx.
func (k LimitKind) LabelIn(ctx context.Context) string {
	if t, ok := limitKindTexts[k.Key]; ok {
		return t[0].T(ctx)
	}
	return k.Label
}

// HelpIn es Help en el idioma de ctx.
func (k LimitKind) HelpIn(ctx context.Context) string {
	if t, ok := limitKindTexts[k.Key]; ok {
		return t[1].T(ctx)
	}
	return k.Help
}

// LimitDuration es un plazo que se puede elegir.
type LimitDuration struct {
	Key, Label string
	D          time.Duration
}

var limitDurationTexts = map[string]idioma.Texto{
	"24h": textos.ComunidadDominioPlazo24h,
	"3d":  textos.ComunidadDominioPlazo3d,
	"7d":  textos.ComunidadDominioPlazo7d,
	"1m":  textos.ComunidadDominioPlazo1m,
	"3m":  textos.ComunidadDominioPlazo3m,
	"6m":  textos.ComunidadDominioPlazo6m,
}

func limitDuration(key string, d time.Duration) LimitDuration {
	return LimitDuration{key, limitDurationTexts[key].En(idioma.ES), d}
}

// LimitDurations va de 24 horas a 6 meses, como en GitHub.
var LimitDurations = []LimitDuration{
	limitDuration("24h", 24*time.Hour),
	limitDuration("3d", 3*24*time.Hour),
	limitDuration("7d", 7*24*time.Hour),
	limitDuration("1m", 30*24*time.Hour),
	limitDuration("3m", 91*24*time.Hour),
	limitDuration("6m", 182*24*time.Hour),
}

// LabelIn es Label en el idioma de ctx.
func (d LimitDuration) LabelIn(ctx context.Context) string {
	if t, ok := limitDurationTexts[d.Key]; ok {
		return t.T(ctx)
	}
	return d.Label
}

// Plazos de la categoría «recién llegados».
const (
	DefaultNewDays = 14
	MaxNewDays     = 365
)

// LimitKindLabel es el nombre de una categoría.
func LimitKindLabel(k string) string { return LimitKindLabelIn(enEspanol, k) }

// LimitKindLabelIn es LimitKindLabel en el idioma de ctx.
func LimitKindLabelIn(ctx context.Context, k string) string {
	for _, x := range LimitKinds {
		if x.Key == k {
			return x.LabelIn(ctx)
		}
	}
	return k
}

// Limit es un límite de interacción de un proyecto.
type Limit struct {
	ID        uuid.UUID
	Kind      string
	NewDays   int
	Reason    string
	CreatedAt time.Time
	ExpiresAt time.Time
	By        string // quién lo puso (solo en el historial)
	LiftedAt  *time.Time
	LiftedBy  string
}

// Active dice si sigue vigente en el instante t.
func (l Limit) Active(t time.Time) bool { return l.LiftedAt == nil && t.Before(l.ExpiresAt) }

func limitOf(r store.InteractionLimit) Limit {
	l := Limit{ID: r.ID, Kind: r.Kind, NewDays: int(r.NewDays), Reason: r.Reason, CreatedAt: r.CreatedAt.Time, ExpiresAt: r.ExpiresAt.Time}
	if r.LiftedAt.Valid {
		t := r.LiftedAt.Time
		l.LiftedAt = &t
	}
	return l
}

// Access dice qué lugar tiene una cuenta en un proyecto: si es de ahí (tiene un rol) y si puede moderarlo. La capa web lo implementa
// con authz; la comunidad no decide permisos, solo los consulta.
type Access func(ctx context.Context, u store.User, p store.Project) (member, maintainer bool)

// SetAccess conecta la consulta de roles. Sin ella nadie es del proyecto y los límites alcanzan a todos.
func (s *Service) SetAccess(a Access) { s.access = a }

func (s *Service) accessOf(ctx context.Context, u store.User, p store.Project) (member, maintainer bool) {
	if s.access == nil {
		return false, false
	}
	return s.access(ctx, u, p)
}

// SetLimit pone un límite al proyecto: reemplaza al vigente, si lo hay. Quien lo pone ya comprobó que modera el proyecto.
func (s *Service) SetLimit(ctx context.Context, p store.Project, by store.User, kind, duration string, newDays int, reason string) (Limit, error) {
	if by.Kind == "agent" {
		return Limit{}, userError{textos.ComunidadDominioLimitesPonen}
	}
	d, newDays, err := limitParts(kind, duration, newDays)
	if err != nil {
		return Limit{}, err
	}
	var out store.InteractionLimit
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		if err := q.LiftInteractionLimits(ctx, store.LiftInteractionLimitsParams{ProjectID: p.ID, LiftedBy: &by.ID}); err != nil {
			return err
		}
		var err error
		out, err = q.CreateInteractionLimit(ctx, store.CreateInteractionLimitParams{
			ProjectID: p.ID, Kind: kind, NewDays: int32(newDays), Reason: clip(strings.TrimSpace(reason), 300), CreatedBy: &by.ID, ExpiresAt: ts(time.Now().Add(d)),
		})
		return err
	})
	if err == nil && s.OnLimit != nil {
		s.OnLimit(ctx, p, kind, out.ExpiresAt.Time)
	}
	return limitOf(out), err
}

// LiftLimit quita el límite vigente antes de que venza. Dice si había alguno.
func (s *Service) LiftLimit(ctx context.Context, p store.Project, by store.User) (bool, error) {
	if _, err := s.ActiveLimit(ctx, p.ID); err != nil {
		if errors.Is(err, ErrNotFound) {
			return false, nil
		}
		return false, err
	}
	if err := s.q.LiftInteractionLimits(ctx, store.LiftInteractionLimitsParams{ProjectID: p.ID, LiftedBy: &by.ID}); err != nil {
		return true, err
	}
	if s.OnLimit != nil {
		s.OnLimit(ctx, p, "", time.Time{})
	}
	return true, nil
}

// ActiveLimit es el límite vigente del proyecto; ErrNotFound si no hay.
func (s *Service) ActiveLimit(ctx context.Context, projectID uuid.UUID) (Limit, error) {
	r, err := s.q.ActiveInteractionLimit(ctx, projectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Limit{}, ErrNotFound
	}
	if err != nil {
		return Limit{}, err
	}
	return limitOf(r), nil
}

// LimitHistory son los últimos límites del proyecto, el más reciente primero.
func (s *Service) LimitHistory(ctx context.Context, projectID uuid.UUID, n int) ([]Limit, error) {
	rows, err := s.q.ListInteractionLimits(ctx, store.ListInteractionLimitsParams{ProjectID: projectID, Limit: int32(n)})
	if err != nil {
		return nil, err
	}
	out := make([]Limit, len(rows))
	for i, r := range rows {
		out[i] = limitOf(store.InteractionLimit{ID: r.ID, ProjectID: r.ProjectID, Kind: r.Kind, NewDays: r.NewDays, Reason: r.Reason, CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt, ExpiresAt: r.ExpiresAt, LiftedAt: r.LiftedAt, LiftedBy: r.LiftedBy})
		out[i].By, out[i].LiftedBy = r.CreatedByHandle, r.LiftedByHandle
	}
	return out, nil
}

// ---------- la puerta ----------

// Action es lo que una cuenta intenta hacer en un proyecto y que los límites y el interruptor pueden frenar.
type Action string

const (
	ActComment    Action = "comentar"
	ActPropose    Action = "proponer"
	ActDiscussion Action = "discusion"
	ActStar       Action = "destacar"
)

func (a Action) verbIn(ctx context.Context) string {
	switch a {
	case ActPropose:
		return textos.ComunidadDominioAccionProponer.T(ctx)
	case ActDiscussion:
		return textos.ComunidadDominioAccionDiscutir.T(ctx)
	case ActStar:
		return textos.ComunidadDominioAccionDestacar.T(ctx)
	}
	return textos.ComunidadDominioAccionParticipar.T(ctx)
}

// Gate dice si la cuenta puede hacer act en el proyecto ahora mismo, según el bloqueo de la organización (org_blocks.go), el interruptor general (policy.go) y los límites de interacción. Devuelve un error que se le
// puede mostrar tal cual, con la fecha hasta la que dura la restricción. Quien tiene un rol en el proyecto nunca queda fuera.
func (s *Service) Gate(ctx context.Context, p store.Project, u store.User, act Action) error {
	member, maintainer := s.accessOf(ctx, u, p)
	return s.GateAs(ctx, p, u, act, member || maintainer)
}

// GateAs es Gate para quien ya sabe si la cuenta es del proyecto (la capa web lo averigua una vez por petición).
func (s *Service) GateAs(ctx context.Context, p store.Project, u store.User, act Action, member bool) error {
	if err := s.AgentReach(ctx, u, p.OrgID); err != nil { // antes que el rol: tenerlo en un proyecto ajeno no abre la puerta
		return err
	}
	if member {
		return nil
	}
	if err := s.checkOrgBlock(ctx, p, u, act); err != nil { // el bloqueo de la organización (org_blocks.go)
		return err
	}
	if err := s.checkPolicy(ctx, p, u, act); err != nil {
		return err
	}
	return s.checkLimit(ctx, p, u, act)
}

func (s *Service) checkLimit(ctx context.Context, p store.Project, u store.User, act Action) error {
	for _, x := range []struct {
		who  idioma.Texto
		read func() (Limit, error)
	}{
		{textos.ComunidadDominioLimitoProyecto, func() (Limit, error) { return s.ActiveLimit(ctx, p.ID) }},
		{textos.ComunidadDominioLimitoOrg, func() (Limit, error) { return s.ActiveOrgLimit(ctx, p.OrgID) }},
	} {
		l, err := x.read()
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		hit, err := s.limitApplies(ctx, p, u, l)
		if err != nil {
			return err
		}
		if hit {
			who := x.who
			return gateData(CodeInteractionLimited, func(ctx context.Context) string {
				until := textos.ComunidadDominioHasta.T(ctx, who.T(ctx), UntilTextIn(ctx, l.ExpiresAt))
				return textos.ComunidadDominioLimiteFrena.T(ctx, act.verbIn(ctx), until, l.ruleIn(ctx))
			})
		}
	}
	return nil
}

func (l Limit) ruleIn(ctx context.Context) string {
	switch l.Kind {
	case LimitMembersOnly:
		return textos.ComunidadDominioReglaMiembros.T(ctx)
	case LimitNoLands:
		return textos.ComunidadDominioReglaSinCambios.T(ctx)
	}
	return textos.ComunidadDominioReglaRecientes.T(ctx, l.NewDays)
}

// limitApplies dice si la cuenta cae en la categoría del límite.
func (s *Service) limitApplies(ctx context.Context, p store.Project, u store.User, l Limit) (bool, error) {
	switch l.Kind {
	case LimitMembersOnly:
		return true, nil
	case LimitNoLands:
		fam, err := s.Family(ctx, Root(u))
		if err != nil {
			return false, err
		}
		n, err := s.q.CountLandsOfHandles(ctx, store.CountLandsOfHandlesParams{ProjectID: p.ID, Column2: s.JigNames(ctx, fam)})
		return n == 0, err
	case LimitNewcomers:
		root, err := s.q.GetUser(ctx, Root(u))
		if err != nil {
			return false, err
		}
		if root.CreatedAt.Valid && time.Since(root.CreatedAt.Time) < time.Duration(l.NewDays)*24*time.Hour {
			return true, nil
		}
		rep, err := s.Reputation(ctx, root.ID)
		return rep.Level == LevelNew, err
	}
	return false, nil
}

// UntilText escribe un instante para un mensaje («el 23 dic 2026, 14:05 UTC»). Va en UTC porque el servidor no sabe en qué
// zona está quien lo lee.
func UntilText(t time.Time) string { return UntilTextIn(enEspanol, t) }

// UntilTextIn es UntilText en el idioma de ctx.
func UntilTextIn(ctx context.Context, t time.Time) string {
	return textos.ComunidadDominioInstanteUTC.T(ctx, idioma.DiaHora(ctx, t.UTC()))
}
