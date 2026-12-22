// Package congelacion son las ventanas de congelación: fechas en que un tronco, o todo el proyecto, no admite cambios
// (docs/diseno/VENTANAS-DE-CONGELACION.md). jighub no decide los lands, los decide jigd, así que frena por dos sitios:
//
//   - lo que entra por jighub (web y API): la puerta de internal/jigd pregunta a Frozen, con el tronco;
//   - lo que entra con `jig` desde una máquina: solo si la ventana es de todo el proyecto, Freno deja el token sin `land`. El
//     alcance de jigd es por proyecto, así que la de un solo tronco ahí no se puede frenar, y la pantalla lo dice.
//
// Saltársela es abrir un pase: lo abre desde la web una persona elegida al poner la ventana, con un motivo, y dura una hora.
package congelacion

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/fecha"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/tokens"
	"jighub/internal/trunks"
)

// Topes.
const (
	MaxLive     = 20                  // ventanas sin acabar por proyecto
	MaxDuration = 92 * 24 * time.Hour // lo más que dura una
	MaxAhead    = 366 * 24 * time.Hour
	MaxExempt   = 20
	MaxReason   = 500
	PassTTL     = time.Hour
	Soon        = 48 * time.Hour // cuánto antes se avisa de una que viene
)

// Principal es el nombre del tronco principal tal como lo guarda una ventana.
const Principal = "principal"

// Window es una ventana que no se ha quitado ni ha acabado.
type Window struct {
	ID        uuid.UUID
	Trunk     string // "" es todo el proyecto
	Starts    time.Time
	Ends      time.Time
	Reason    string
	Exempt    []uuid.UUID
	CreatedBy string // @cuenta; vacío si ya no existe
	// ExemptHandles y Passes los rellena List.
	ExemptHandles []string
	Passes        []Pass
}

// Pass es un pase abierto para saltarse una ventana.
type Pass struct {
	Handle  string
	Reason  string
	Created time.Time
	Expires time.Time
}

// Active dice si rige en t.
func (w Window) Active(t time.Time) bool { return !t.Before(w.Starts) && t.Before(w.Ends) }

// Open dice si ya se puede abrir un pase: rige, o empieza antes de que caduque un token pedido ahora.
func (w Window) Open(t time.Time) bool {
	return !t.Add(tokens.AccessTTL).Before(w.Starts) && t.Before(w.Ends)
}

// Scope es a qué se aplica, para una frase.
func (w Window) Scope() string {
	if w.Trunk == "" {
		return "todo el proyecto"
	}
	return "el tronco «" + w.Trunk + "»"
}

// When escribe una fecha de una ventana: siempre en UTC y diciéndolo.
func When(t time.Time) string { return fecha.DiaHora(t.UTC()) + " UTC" }

// Service pone, quita y hace cumplir las ventanas.
type Service struct {
	pool *pgxpool.Pool
	az   *authz.Authorizer
	// TrunkNames lista los troncos abiertos del proyecto en jig, para no aceptar un nombre mal escrito. nil no comprueba.
	TrunkNames func(ctx context.Context, jigdProject string) ([]string, error)
	// ByNetwork: jighub habla con jig por red, así que el token sin `land` también frena a `jig`.
	ByNetwork bool
	Now       func() time.Time
}

// New crea el servicio.
func New(pool *pgxpool.Pool, az *authz.Authorizer) *Service {
	return &Service{pool: pool, az: az, Now: time.Now}
}

func (s *Service) db() db.Joined { return db.Joined{Pool: s.pool} }

func (s *Service) audit(ctx context.Context, e audit.Event) { audit.New(store.New(s.db())).Log(ctx, e) }

// ---------- hacerlas cumplir ----------

// match es una ventana que afecta a una entrada, con lo que hace falta para anotarla.
type match struct {
	Window
	projectID, orgID uuid.UUID
	pass             *string // motivo del pase abierto de quien pregunta
}

// stops dice si la ventana frena a actor: solo la pasa una persona con un pase abierto.
func (m match) stops(actor authz.Actor) bool { return m.pass == nil || !actor.IsHuman() }

func (m match) message(actor authz.Actor, now time.Time) string {
	what := "El proyecto"
	if m.Trunk != "" {
		what = "El tronco «" + m.Trunk + "»"
	}
	when := " está congelado hasta el " + When(m.Ends)
	if m.Starts.After(now) { // la puerta de entrada cuenta la que empieza antes de que caduque un token
		when = " se congela el " + When(m.Starts) + " y sigue así hasta el " + When(m.Ends)
	}
	msg := fmt.Sprintf("%s%s. Motivo: %s.", what, when, strings.TrimRight(m.Reason, ". "))
	if actor.IsHuman() && slices.Contains(m.Exempt, actor.ID) {
		msg += " Puedes saltártela: abre un pase, con tu motivo, en la página Congelación del proyecto."
	}
	return msg
}

const matchCols = `SELECT w.id, w.project_id, p.org_id, w.trunk, w.starts_at, w.ends_at, w.reason, w.exempt,
  (SELECT s.reason FROM freeze_passes s WHERE s.window_id = w.id AND s.user_id = $1 AND s.expires_at > $2 ORDER BY s.expires_at DESC LIMIT 1)
FROM freeze_windows w JOIN projects p ON p.id = w.project_id
WHERE w.cancelled_at IS NULL AND w.ends_at > $2 AND w.starts_at <= $3 AND (w.trunk = '' OR w.trunk = $4) AND `

// matches son las ventanas de un proyecto que afectan a trunk ("" mira solo las de todo el proyecto) entre now y until.
func (s *Service) matches(ctx context.Context, where string, project any, trunk string, actor authz.Actor, now, until time.Time) ([]match, error) {
	ctx = rls.Maintenance(ctx, "saber si una ventana de congelación frena una entrada")
	rows, err := s.db().Query(ctx, matchCols+where+` ORDER BY w.ends_at DESC`, actor.ID, now, until, trunk, project)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (match, error) {
		var m match
		err := r.Scan(&m.ID, &m.projectID, &m.orgID, &m.Trunk, &m.Starts, &m.Ends, &m.Reason, &m.Exempt, &m.pass)
		return m, err
	})
}

func (s *Service) note(ctx context.Context, m match, actor authz.Actor, action, result, trunk, op string) {
	d := map[string]any{"ventana": m.ID.String(), "tronco": trunk, "operacion": op, "motivo_ventana": m.Reason}
	if m.pass != nil {
		d["motivo_pase"] = *m.pass
	}
	s.audit(rls.WithOrg(ctx, m.orgID), audit.Event{OrgID: &m.orgID, Action: action, ResourceKind: "project",
		ResourceID: m.projectID.String(), Result: result, Detail: d}.By(actor))
}

// Frozen dice si la cuenta de ctx puede meter algo ahora en ese tronco del proyecto de jig; devuelve la frase del rechazo, o
// vacío. op es la operación que va a escribir, y entonces queda en la auditoría; vacío es solo preguntar.
func (s *Service) Frozen(ctx context.Context, jigdProject, trunk, op string) (string, error) {
	if trunk == "" {
		trunk = Principal
	}
	actor, _ := authz.ActorFrom(ctx) // sin nadie (una tarea de fondo) no hay pase
	now := s.Now()
	found, err := s.matches(ctx, `p.jigd_project = $5`, jigdProject, trunk, actor, now, now)
	if err != nil {
		return "", err
	}
	for _, m := range found {
		if m.stops(actor) {
			if op != "" {
				s.note(ctx, m, actor, audit.FreezeBlocked, audit.Denied, trunk, op)
			}
			return m.message(actor, now) + " No cambió nada.", nil
		}
	}
	if op != "" {
		for _, m := range found {
			s.note(ctx, m, actor, audit.FreezeEntered, audit.OK, trunk, op)
		}
	}
	return "", nil
}

// Freno es la ventana de todo el proyecto en la puerta de entrada (internal/tokens): quien no tenga pase no recibe `land`. Cuenta
// la que empieza antes de que caduque el token que se va a firmar.
func (s *Service) Freno() tokens.Freno {
	return func(ctx context.Context, actor authz.Actor, p store.Project, ahora time.Time) (*tokens.Veto, error) {
		found, err := s.matches(ctx, `w.project_id = $5`, p.ID, "", actor, ahora, ahora.Add(tokens.AccessTTL))
		if err != nil {
			return nil, err
		}
		for _, m := range found {
			if m.stops(actor) {
				return &tokens.Veto{Motivo: m.message(actor, ahora), Hasta: m.Ends}, nil
			}
		}
		return nil, nil
	}
}

// ---------- verlas ----------

// List son las ventanas sin quitar que no han acabado, la que antes empieza primero, con quién puede saltárselas y los pases
// abiertos. Quién ve esas dos cosas lo decide quien llama.
func (s *Service) List(ctx context.Context, projectID uuid.UUID) ([]Window, error) {
	now := s.Now()
	rows, err := s.db().Query(ctx, `SELECT w.id, w.trunk, w.starts_at, w.ends_at, w.reason, w.exempt, COALESCE(u.handle, ''),
  ARRAY(SELECT e.handle FROM users e WHERE e.id = ANY(w.exempt) ORDER BY e.handle)::text[]
FROM freeze_windows w LEFT JOIN users u ON u.id = w.created_by
WHERE w.project_id = $1 AND w.cancelled_at IS NULL AND w.ends_at > $2 ORDER BY w.starts_at, w.id`, projectID, now)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Window, error) {
		var w Window
		err := r.Scan(&w.ID, &w.Trunk, &w.Starts, &w.Ends, &w.Reason, &w.Exempt, &w.CreatedBy, &w.ExemptHandles)
		return w, err
	})
	if err != nil || len(out) == 0 {
		return out, err
	}
	rows, err = s.db().Query(ctx, `SELECT f.window_id, u.handle, f.reason, f.created_at, f.expires_at
FROM freeze_passes f JOIN users u ON u.id = f.user_id
WHERE f.project_id = $1 AND f.expires_at > $2 ORDER BY f.created_at`, projectID, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var p Pass
		if err := rows.Scan(&id, &p.Handle, &p.Reason, &p.Created, &p.Expires); err != nil {
			return nil, err
		}
		if i := slices.IndexFunc(out, func(w Window) bool { return w.ID == id }); i >= 0 {
			out[i].Passes = append(out[i].Passes, p)
		}
	}
	return out, rows.Err()
}

// Notice es la ventana de la que hay que avisar: una que rige (antes la de todo el proyecto) o, si no, la primera que empieza
// en menos de Soon.
func Notice(windows []Window, now time.Time) (Window, bool) {
	var found Window
	ok := false
	for _, w := range windows {
		if w.Active(now) && (!ok || !found.Active(now) || w.Trunk == "") {
			found, ok = w, true
		} else if !ok && w.Starts.After(now) && w.Starts.Sub(now) <= Soon {
			found, ok = w, true
		}
	}
	return found, ok
}

// ---------- ponerlas, quitarlas y saltárselas ----------

// Input es lo que se pide para una ventana. Trunk vacío es todo el proyecto; Starts cero, desde ahora.
type Input struct {
	Trunk        string
	Starts, Ends time.Time
	Reason       string
	Exempt       []string // cuentas, con o sin @
}

func refuse(kind accounts.Kind, format string, a ...any) error {
	return &accounts.Error{Kind: kind, Msg: fmt.Sprintf(format, a...)}
}

// manages dice si actor pone y quita ventanas: una persona que ajusta el proyecto.
func (s *Service) manages(ctx context.Context, actor authz.Actor, p store.Project) bool {
	return actor.IsHuman() && s.az.Can(ctx, actor, authz.ProjectSettings, authz.ProjectRes(p))
}

const onlyManagers = "Las ventanas de congelación las pone y las quita una persona que administra el proyecto."

func cleanReason(in string) (string, error) {
	r := strings.TrimSpace(in)
	if r == "" {
		return "", refuse(accounts.KindInvalid, "Escribe el motivo: es lo que verá quien se encuentre la puerta cerrada.")
	}
	if utf8.RuneCountInString(r) > MaxReason {
		return "", refuse(accounts.KindInvalid, "El motivo admite hasta %d caracteres.", MaxReason)
	}
	return r, nil
}

func (s *Service) trunk(ctx context.Context, p store.Project, in string) (string, error) {
	name := strings.TrimSpace(in)
	if name == "" || name == Principal {
		return name, nil
	}
	if trunks.ValidTrunkName(name) != nil || strings.HasPrefix(name, "propuesta/") {
		return "", refuse(accounts.KindInvalid, "Ese tronco no se puede congelar. Los troncos de las propuestas no se congelan: congela adonde se unen.")
	}
	if s.TrunkNames == nil {
		return name, nil
	}
	names, err := s.TrunkNames(ctx, p.JigdProject)
	if err != nil {
		return "", refuse(accounts.KindConflict, "No pudimos leer los troncos del proyecto en jig. No se guardó nada; vuelve a intentarlo.")
	}
	if !slices.Contains(names, name) {
		return "", refuse(accounts.KindInvalid, "El proyecto no tiene un tronco abierto que se llame así.")
	}
	return name, nil
}

// exempt resuelve las cuentas que podrán saltarse la ventana: personas que pueden meter cambios en el proyecto.
func (s *Service) exempt(ctx context.Context, p store.Project, in []string) ([]uuid.UUID, []string, error) {
	q := store.New(s.db())
	ids, handles := []uuid.UUID{}, []string{}
	for _, raw := range in {
		h := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(raw), "@"))
		if h == "" || slices.Contains(handles, h) {
			continue
		}
		if len(handles) == MaxExempt {
			return nil, nil, refuse(accounts.KindInvalid, "Una ventana admite hasta %d personas que puedan saltársela.", MaxExempt)
		}
		u, err := q.GetUserByHandleLower(ctx, h)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, nil, err
		}
		a := authz.ActorOf(u)
		if err != nil || !a.IsHuman() || a.Disabled || !s.az.Can(ctx, a, authz.ProjectLand, authz.ProjectRes(p)) {
			shown := []rune(h)
			if len(shown) > 40 {
				shown = shown[:40]
			}
			return nil, nil, refuse(accounts.KindInvalid, "@%s no puede quedar como excepción: tiene que ser una persona que pueda meter cambios en este proyecto.", string(shown))
		}
		ids, handles = append(ids, u.ID), append(handles, h)
	}
	return ids, handles, nil
}

// Create pone una ventana.
func (s *Service) Create(ctx context.Context, c accounts.Caller, p store.Project, in Input) (Window, error) {
	if !s.manages(ctx, c.Actor, p) {
		return Window{}, refuse(accounts.KindForbidden, onlyManagers)
	}
	if p.ArchivedAt.Valid {
		return Window{}, refuse(accounts.KindConflict, "El proyecto está archivado: ya no entra nada.")
	}
	reason, err := cleanReason(in.Reason)
	if err != nil {
		return Window{}, err
	}
	now := s.Now().UTC()
	starts, ends := in.Starts.UTC(), in.Ends.UTC()
	if in.Starts.IsZero() || starts.Before(now) { // no se congela hacia atrás
		starts = now
	}
	switch {
	case in.Ends.IsZero():
		return Window{}, refuse(accounts.KindInvalid, "Di hasta cuándo dura.")
	case !ends.After(starts):
		return Window{}, refuse(accounts.KindInvalid, "El final tiene que ser posterior al principio y a la hora de ahora (%s).", When(now))
	case ends.Sub(starts) > MaxDuration:
		return Window{}, refuse(accounts.KindInvalid, "Una ventana dura como mucho %d días.", int(MaxDuration.Hours()/24))
	case starts.Sub(now) > MaxAhead:
		return Window{}, refuse(accounts.KindInvalid, "Una ventana se pone con un año de antelación como mucho.")
	}
	trunk, err := s.trunk(ctx, p, in.Trunk)
	if err != nil {
		return Window{}, err
	}
	ids, handles, err := s.exempt(ctx, p, in.Exempt)
	if err != nil {
		return Window{}, err
	}
	w := Window{Trunk: trunk, Starts: starts, Ends: ends, Reason: reason, Exempt: ids, ExemptHandles: handles, CreatedBy: c.Actor.Handle}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, "freeze:"+p.ID.String()); err != nil {
			return err
		}
		var live int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM freeze_windows WHERE project_id = $1 AND cancelled_at IS NULL AND ends_at > $2`, p.ID, now).Scan(&live); err != nil {
			return err
		}
		if live >= MaxLive {
			return refuse(accounts.KindConflict, "El proyecto ya tiene %d ventanas sin acabar, que son el máximo. Quita alguna.", MaxLive)
		}
		if err := tx.QueryRow(ctx, `INSERT INTO freeze_windows (project_id, trunk, starts_at, ends_at, reason, exempt, created_by)
VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`, p.ID, w.Trunk, w.Starts, w.Ends, w.Reason, w.Exempt, c.Actor.ID).Scan(&w.ID); err != nil {
			return err
		}
		return audit.Write(ctx, store.New(tx), audit.Event{OrgID: &p.OrgID, Action: audit.FreezeCreated, ResourceKind: "project",
			ResourceID: p.ID.String(), IP: c.IP, Detail: map[string]any{"ventana": w.ID.String(), "tronco": w.Trunk, "desde": w.Starts,
				"hasta": w.Ends, "motivo": w.Reason, "excepciones": handles}}.By(c.Actor))
	})
	if err != nil {
		return Window{}, err
	}
	return w, nil
}

// End quita una ventana antes de que acabe, esté rigiendo o por venir.
func (s *Service) End(ctx context.Context, c accounts.Caller, p store.Project, id uuid.UUID) error {
	if !s.manages(ctx, c.Actor, p) {
		return refuse(accounts.KindForbidden, onlyManagers)
	}
	now := s.Now().UTC()
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var trunk, reason string
		err := tx.QueryRow(ctx, `UPDATE freeze_windows SET cancelled_at = $3, cancelled_by = $4
WHERE id = $1 AND project_id = $2 AND cancelled_at IS NULL AND ends_at > $3 RETURNING trunk, reason`, id, p.ID, now, c.Actor.ID).Scan(&trunk, &reason)
		if errors.Is(err, pgx.ErrNoRows) {
			return refuse(accounts.KindNotFound, "Esa ventana no existe, ya acabó o ya la quitaron.")
		}
		if err != nil {
			return err
		}
		return audit.Write(ctx, store.New(tx), audit.Event{OrgID: &p.OrgID, Action: audit.FreezeEnded, ResourceKind: "project",
			ResourceID: p.ID.String(), IP: c.IP, Detail: map[string]any{"ventana": id.String(), "tronco": trunk, "motivo": reason}}.By(c.Actor))
	})
}

// OpenPass abre el pase de quien llama para la ventana id: una persona de la excepción, con su sesión en la web y un motivo.
func (s *Service) OpenPass(ctx context.Context, c accounts.Caller, p store.Project, id uuid.UUID, why string) (Pass, error) {
	reason, err := cleanReason(why)
	if err != nil {
		return Pass{}, refuse(accounts.KindInvalid, "Escribe por qué te saltas la congelación (hasta %d caracteres): queda apuntado.", MaxReason)
	}
	now := s.Now().UTC()
	out := Pass{Handle: c.Actor.Handle, Reason: reason, Created: now}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var starts, ends time.Time
		var exempt []uuid.UUID
		err := tx.QueryRow(ctx, `SELECT starts_at, ends_at, exempt FROM freeze_windows
WHERE id = $1 AND project_id = $2 AND cancelled_at IS NULL AND ends_at > $3 FOR SHARE`, id, p.ID, now).Scan(&starts, &ends, &exempt)
		if errors.Is(err, pgx.ErrNoRows) {
			return refuse(accounts.KindNotFound, "Esa ventana no existe, ya acabó o la quitaron.")
		}
		if err != nil {
			return err
		}
		if c.Actor.Token != nil || !c.Actor.IsHuman() || !slices.Contains(exempt, c.Actor.ID) ||
			!s.az.Can(ctx, c.Actor, authz.ProjectLand, authz.ProjectRes(p)) {
			return refuse(accounts.KindForbidden, "No estás entre las personas que pueden saltarse esta ventana.")
		}
		if !(Window{Starts: starts, Ends: ends}).Open(now) {
			return refuse(accounts.KindConflict, "La ventana todavía no empezó: el pase se abre cuando vaya a regir.")
		}
		out.Expires = now.Add(PassTTL)
		if ends.Before(out.Expires) {
			out.Expires = ends
		}
		if _, err := tx.Exec(ctx, `INSERT INTO freeze_passes (project_id, window_id, user_id, reason, created_at, expires_at)
VALUES ($1, $2, $3, $4, $5, $6)`, p.ID, id, c.Actor.ID, reason, now, out.Expires); err != nil {
			return err
		}
		return audit.Write(ctx, store.New(tx), audit.Event{OrgID: &p.OrgID, Action: audit.FreezePass, ResourceKind: "project",
			ResourceID: p.ID.String(), IP: c.IP, Detail: map[string]any{"ventana": id.String(), "motivo": reason, "hasta": out.Expires}}.By(c.Actor))
	})
	if accounts.KindOf(err) == accounts.KindForbidden {
		s.audit(ctx, audit.Event{OrgID: &p.OrgID, Action: audit.FreezeBlocked, ResourceKind: "project", ResourceID: p.ID.String(),
			Result: audit.Denied, IP: c.IP, Detail: map[string]any{"ventana": id.String(), "operacion": "pase"}}.By(c.Actor))
	}
	if err != nil {
		return Pass{}, err
	}
	return out, nil
}
