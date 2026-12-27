// Package congelacion son las ventanas de congelación: fechas en que un tronco, o todo el proyecto, no admite cambios
// (docs/diseno/VENTANAS-DE-CONGELACION.md). jighub no decide los lands, los decide jigd, así que frena por dos sitios:
//
//   - lo que entra por jighub (web y API): la puerta de internal/jigd pregunta a Frozen, con el tronco;
//   - lo que entra con `jig` desde una máquina: si jigd anuncia `freeze_windows`, lo frena jig, al que se le pasan las
//     ventanas (jig.go). Además, si la ventana es de todo el proyecto, Freno deja el token sin `land` (o solo con el de los
//     troncos de las propuestas, si jig los deja fuera); si es de un tronco, Troncos (troncos.go) da `land` solo en los demás,
//     cuando jigd lo entiende. Sin nada de eso la pantalla dice que no se frena.
//
// Saltársela es abrir un pase: lo abre desde la web una persona elegida al poner la ventana, con un motivo, y dura una hora.
package congelacion

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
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
	"jighub/internal/idioma"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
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
	Weekly    bool   // al acabar se pone la siguiente, una semana después (repetir.go)
	FromOrg   bool   // la puso la organización (organizacion.go): se quita allí
	// ExemptHandles y Passes los rellena List.
	ExemptHandles []string
	Passes        []Pass
	// Jig dice que jig ya la aplica; Pending, que la tiene que aplicar y aún no la tiene tal cual; JigError, por qué no la aceptó.
	Jig, Pending bool
	JigError     string
}

// Pass es un pase abierto para saltarse una ventana.
type Pass struct {
	Handle  string
	Reason  string
	Created time.Time
	Expires time.Time
	// Pending lo rellena OpenPass: jig aplica las ventanas y aún no sabe de este pase.
	Pending bool
}

// Lo que le pasa a un pase (PassEvent.State). PassAsked es pedirlo; los demás son su resultado.
const (
	PassAsked     = ""
	PassOpened    = "opened" // lo abrió quien ya podía
	PassApproved  = "approved"
	PassRejected  = "rejected"
	PassWithdrawn = "withdrawn" // lo retiró quien lo pidió
)

// PassEvent es lo que se cuenta de un pase (Service.OnPass). No lleva el motivo: es texto de quien lo pidió.
type PassEvent struct {
	ID      uuid.UUID
	Window  uuid.UUID
	Handle  string // para quién es
	State   string
	By      string    // quién lo hizo
	Expires time.Time // cero si no hay pase abierto
}

func (s *Service) passed(ctx context.Context, projectID uuid.UUID, ev PassEvent) {
	if s.OnPass != nil {
		s.OnPass(ctx, projectID, ev)
	}
}

// Active dice si rige en t.
func (w Window) Active(t time.Time) bool { return !t.Before(w.Starts) && t.Before(w.Ends) }

// Open dice si ya se puede abrir un pase: rige, o empieza antes de que caduque un token pedido ahora.
func (w Window) Open(t time.Time) bool {
	return !t.Add(tokens.AccessTTL).Before(w.Starts) && t.Before(w.Ends)
}

// Scope es a qué se aplica, para una frase, en español.
func (w Window) Scope() string { return w.ScopeIn(textos.EntregaAES()) }

// ScopeIn es lo mismo en el idioma de ctx.
func (w Window) ScopeIn(ctx context.Context) string {
	if w.Trunk == "" {
		return textos.EntregaATodoProyectoMin.T(ctx)
	}
	return textos.EntregaAElTroncoMin.T(ctx, w.Trunk)
}

// When escribe una fecha de una ventana: siempre en UTC y diciéndolo.
func When(t time.Time) string { return fecha.DiaHora(t.UTC()) + " UTC" }

// Service pone, quita y hace cumplir las ventanas.
type Service struct {
	pool *pgxpool.Pool
	az   *authz.Authorizer
	au   *audit.Recorder // uno para todo el servicio: los rechazos se agrupan por él
	// TrunkNames lista los troncos abiertos del proyecto en jig, para no aceptar un nombre mal escrito. nil no comprueba.
	TrunkNames func(ctx context.Context, jigdProject string) ([]string, error)
	// ByNetwork: jighub habla con jig por red, así que el token sin `land` también frena a `jig`.
	ByNetwork bool
	// Jig es a quien se le pasan las ventanas (jig.go). nil: solo jighub.
	Jig Jigd
	// TrunkScope dice si jigd entiende `land:<tronco>` (jigd.Client.LandTrunkScope). nil: no.
	TrunkScope func(ctx context.Context) (bool, error)
	Now        func() time.Time
	// OnChange, si no es nil, se llama por cada proyecto al que se le pone (ended false) o se le quita una ventana, ya
	// guardada; by es quien lo hizo («» si es la serie semanal). Los webhooks se enganchan aquí.
	OnChange func(ctx context.Context, projectID uuid.UUID, w Window, by string, ended bool)
	// OnPass, si no es nil, se llama cuando alguien pide un pase, lo abre o se decide su petición, ya guardado.
	OnPass func(ctx context.Context, projectID uuid.UUID, ev PassEvent)
	locks  sync.Map // un candado por proyecto para lo que se manda a jig
}

// New crea el servicio.
func New(pool *pgxpool.Pool, az *authz.Authorizer) *Service {
	return &Service{pool: pool, az: az, au: audit.New(store.New(db.Joined{Pool: pool})), Now: time.Now}
}

func (s *Service) db() db.Joined { return db.Joined{Pool: s.pool} }

func (s *Service) audit(ctx context.Context, e audit.Event) { s.au.Log(ctx, e) }

// ---------- hacerlas cumplir ----------

// match es una ventana que afecta a una entrada, con lo que hace falta para anotarla.
type match struct {
	Window
	projectID, orgID uuid.UUID
	pass             *string // motivo del pase abierto de quien pregunta
	noPass           bool    // un pase no serviría (PassUseless): no se ofrece
	proposals        bool    // es de todo el proyecto y deja subir versiones de propuestas (ProposalsOpen)
}

// stops dice si la ventana frena a actor: solo la pasa una persona con un pase abierto.
func (m match) stops(actor authz.Actor) bool { return m.pass == nil || !actor.IsHuman() }

func (m match) message(actor authz.Actor, now time.Time) textos.EntregaAFrase {
	offer := !m.noPass && actor.IsHuman() && slices.Contains(m.Exempt, actor.ID)
	return func(ctx context.Context) string {
		what := textos.EntregaAElProyectoMay.T(ctx)
		if m.Trunk != "" {
			what = textos.EntregaAElTroncoMay.T(ctx, m.Trunk)
		}
		when := textos.EntregaACongeladoHasta.T(ctx, textos.EntregaACuando(ctx, m.Ends))
		if m.Starts.After(now) { // la puerta de entrada cuenta la que empieza antes de que caduque un token
			when = textos.EntregaASeCongela.T(ctx, textos.EntregaACuando(ctx, m.Starts), textos.EntregaACuando(ctx, m.Ends))
		}
		msg := textos.EntregaAFrenoMotivo.T(ctx, what, when, strings.TrimRight(m.Reason, ". "))
		if m.proposals {
			msg += textos.EntregaAPropuestasSiguen.T(ctx)
		}
		if offer {
			msg += textos.EntregaAPuedesSaltartela.T(ctx)
		}
		return msg
	}
}

const matchCols = `SELECT w.id, w.project_id, p.org_id, w.trunk, w.starts_at, w.ends_at, w.reason, w.exempt,
  (SELECT s.reason FROM freeze_passes s WHERE s.window_id = w.id AND s.user_id = $1 AND s.expires_at > $2 ORDER BY s.expires_at DESC LIMIT 1)
FROM freeze_windows w JOIN projects p ON p.id = w.project_id
WHERE w.cancelled_at IS NULL AND w.ends_at > $2 AND w.starts_at <= $3 AND (w.trunk = '' OR w.trunk = $4) AND `

// matches son las ventanas de un proyecto que afectan a trunk ("" mira solo las de todo el proyecto) entre now y until.
func (s *Service) matches(ctx context.Context, where string, project any, trunk string, actor authz.Actor, now, until time.Time) ([]match, error) {
	ctx = rls.Maintenance(ctx, "saber si una ventana de congelación frena una entrada") // idioma: no (registro)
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
			m.noPass = s.PassUseless(ctx)
			m.proposals = m.Trunk == "" && s.ProposalsOpen(ctx)
			if op != "" {
				s.note(ctx, m, actor, audit.FreezeBlocked, audit.Denied, trunk, op)
			}
			return m.message(actor, now).ES() + textos.EntregaANoCambioNada.En(idioma.ES), nil // en español: lo leen la API y el MCP
		}
	}
	if op != "" {
		for _, m := range found {
			s.note(ctx, m, actor, audit.FreezeEntered, audit.OK, trunk, op)
		}
	}
	return "", nil
}

// Freno es la ventana de todo el proyecto en la puerta de entrada (internal/tokens): quien no tenga pase no recibe `land`, salvo
// el de los troncos de las propuestas cuando jig los deja fuera. Cuenta la que empieza antes de que caduque el token que se va a
// firmar.
func (s *Service) Freno() tokens.Freno {
	return func(ctx context.Context, actor authz.Actor, p store.Project, ahora time.Time) (*tokens.Veto, error) {
		found, err := s.matches(ctx, `w.project_id = $5`, p.ID, "", actor, ahora, ahora.Add(tokens.AccessTTL))
		if err != nil {
			return nil, err
		}
		for _, m := range found {
			if m.stops(actor) {
				m.noPass, m.proposals = s.PassUseless(ctx), s.ProposalsOpen(ctx)
				said := m.message(actor, ahora)
				return &tokens.Veto{Motivo: said.ES(), Dicho: said, Hasta: m.Ends, DejaPropuestas: m.proposals}, nil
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
  ARRAY(SELECT e.handle FROM users e WHERE e.id = ANY(w.exempt) ORDER BY e.handle)::text[], w.jig_id, w.jig_exempt, w.jig_error, w.repeat_weekly,
  COALESCE(w.org_freeze_org = w.org_id, false)
FROM freeze_windows w LEFT JOIN users u ON u.id = w.created_by
WHERE w.project_id = $1 AND w.cancelled_at IS NULL AND w.ends_at > $2 ORDER BY w.starts_at, w.id`, projectID, now)
	if err != nil {
		return nil, err
	}
	// Lo que jig tiene de cada una, hasta saber los pases.
	jigIDs, jigExempt := map[uuid.UUID]*int64{}, map[uuid.UUID][]string{}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Window, error) {
		var w Window
		var id *int64
		var exempt []string
		err := r.Scan(&w.ID, &w.Trunk, &w.Starts, &w.Ends, &w.Reason, &w.Exempt, &w.CreatedBy, &w.ExemptHandles, &id, &exempt, &w.JigError, &w.Weekly, &w.FromOrg)
		jigIDs[w.ID], jigExempt[w.ID] = id, exempt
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
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if s.Enforcement(ctx) == OnlyJighub {
		for i := range out {
			out[i].JigError = ""
		}
		return out, nil
	}
	for i, w := range out {
		passes := []string{}
		if s.ByNetwork {
			for _, p := range w.Passes {
				if !slices.Contains(passes, p.Handle) {
					passes = append(passes, p.Handle)
				}
			}
		}
		out[i].Jig = jigIDs[w.ID] != nil && sameSet(jigExempt[w.ID], passes)
		out[i].Pending = !out[i].Jig
	}
	return out, nil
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
	Weekly       bool     // repetirla cada semana
}

func refuse(kind accounts.Kind, format string, a ...any) error {
	return &accounts.Error{Kind: kind, Msg: fmt.Sprintf(format, a...)}
}

// refuseEntregaA es refuse con la frase en los dos idiomas.
func refuseEntregaA(kind accounts.Kind, t idioma.Texto) error {
	return textos.EntregaAConTexto(&accounts.Error{Kind: kind, Msg: t.En(idioma.ES)}, t)
}

func refuseEntregaADatos(kind accounts.Kind, f textos.EntregaAFrase) error {
	return textos.EntregaAConFrase(&accounts.Error{Kind: kind, Msg: f.ES()}, f)
}

// manages dice si actor pone y quita ventanas: una persona que ajusta el proyecto.
func (s *Service) manages(ctx context.Context, actor authz.Actor, p store.Project) bool {
	return actor.IsHuman() && s.az.Can(ctx, actor, authz.ProjectSettings, authz.ProjectRes(p))
}

func cleanReason(in string) (string, error) {
	r := strings.TrimSpace(in)
	if r == "" {
		return "", refuseEntregaA(accounts.KindInvalid, textos.EntregaAEscribeMotivo)
	}
	if utf8.RuneCountInString(r) > MaxReason {
		return "", refuseEntregaADatos(accounts.KindInvalid, func(ctx context.Context) string { return textos.EntregaAMotivoLargo.T(ctx, MaxReason) })
	}
	return r, nil
}

func (s *Service) trunk(ctx context.Context, p store.Project, in string) (string, error) {
	name := strings.TrimSpace(in)
	if name == "" || name == Principal {
		return name, nil
	}
	if trunks.ValidTrunkName(name) != nil || strings.HasPrefix(name, "propuesta/") {
		return "", refuseEntregaA(accounts.KindInvalid, textos.EntregaATroncoPropuesta)
	}
	if s.TrunkNames == nil {
		return name, nil
	}
	names, err := s.TrunkNames(ctx, p.JigdProject)
	if err != nil {
		return "", refuseEntregaA(accounts.KindConflict, textos.EntregaANoLeerTroncos)
	}
	if !slices.Contains(names, name) {
		return "", refuseEntregaA(accounts.KindInvalid, textos.EntregaASinTroncoAbierto)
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
			return nil, nil, refuseEntregaADatos(accounts.KindInvalid, func(ctx context.Context) string { return textos.EntregaAMaxExcepciones.T(ctx, MaxExempt) })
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
			return nil, nil, refuseEntregaADatos(accounts.KindInvalid, func(ctx context.Context) string { return textos.EntregaANoExcepcion.T(ctx, string(shown)) })
		}
		ids, handles = append(ids, u.ID), append(handles, h)
	}
	return ids, handles, nil
}

// span son las fechas de una ventana que se pide, ya comprobadas, y la hora de ahora.
func (s *Service) span(in Input) (now, starts, ends time.Time, err error) {
	now = s.Now().UTC()
	starts, ends = in.Starts.UTC(), in.Ends.UTC()
	if in.Starts.IsZero() || starts.Before(now) { // no se congela hacia atrás
		starts = now
	}
	switch {
	case in.Ends.IsZero():
		err = refuseEntregaA(accounts.KindInvalid, textos.EntregaADiHastaCuando)
	case !ends.After(starts):
		err = refuseEntregaADatos(accounts.KindInvalid, func(ctx context.Context) string {
			return textos.EntregaAFinalPosterior.T(ctx, textos.EntregaACuando(ctx, now))
		})
	case ends.Sub(starts) > MaxDuration:
		err = refuseEntregaADatos(accounts.KindInvalid, func(ctx context.Context) string { return textos.EntregaAMaxDias.T(ctx, int(MaxDuration.Hours()/24)) })
	case in.Weekly && ends.Sub(starts) > MaxWeekly:
		err = refuseEntregaADatos(accounts.KindInvalid, func(ctx context.Context) string {
			return textos.EntregaAMaxDiasSemanal.T(ctx, int(MaxWeekly.Hours()/24))
		})
	case starts.Sub(now) > MaxAhead:
		err = refuseEntregaA(accounts.KindInvalid, textos.EntregaAUnAnoAntes)
	}
	return now, starts, ends, err
}

// Create pone una ventana.
func (s *Service) Create(ctx context.Context, c accounts.Caller, p store.Project, in Input) (Window, error) {
	if !s.manages(ctx, c.Actor, p) {
		return Window{}, refuseEntregaA(accounts.KindForbidden, textos.EntregaASoloAdmin)
	}
	if p.ArchivedAt.Valid {
		return Window{}, refuseEntregaA(accounts.KindConflict, textos.EntregaAArchivadoNoEntra)
	}
	reason, err := cleanReason(in.Reason)
	if err != nil {
		return Window{}, err
	}
	now, starts, ends, err := s.span(in)
	if err != nil {
		return Window{}, err
	}
	trunk, err := s.trunk(ctx, p, in.Trunk)
	if err != nil {
		return Window{}, err
	}
	ids, handles, err := s.exempt(ctx, p, in.Exempt)
	if err != nil {
		return Window{}, err
	}
	w := Window{Trunk: trunk, Starts: starts, Ends: ends, Reason: reason, Exempt: ids, ExemptHandles: handles, CreatedBy: c.Actor.Handle, Weekly: in.Weekly}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, "freeze:"+p.ID.String()); err != nil {
			return err
		}
		var live int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM freeze_windows WHERE project_id = $1 AND cancelled_at IS NULL AND ends_at > $2
AND org_freeze IS NULL`, p.ID, now).Scan(&live); err != nil {
			return err
		}
		if live >= MaxLive {
			return refuseEntregaADatos(accounts.KindConflict, func(ctx context.Context) string { return textos.EntregaAMaxVentanas.T(ctx, MaxLive) })
		}
		if err := tx.QueryRow(ctx, `INSERT INTO freeze_windows (project_id, trunk, starts_at, ends_at, reason, exempt, created_by, repeat_weekly)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id`, p.ID, w.Trunk, w.Starts, w.Ends, w.Reason, w.Exempt, c.Actor.ID, w.Weekly).Scan(&w.ID); err != nil {
			return err
		}
		return audit.Write(ctx, store.New(tx), audit.Event{OrgID: &p.OrgID, Action: audit.FreezeCreated, ResourceKind: "project",
			ResourceID: p.ID.String(), IP: c.IP, Detail: map[string]any{"ventana": w.ID.String(), "tronco": w.Trunk, "desde": w.Starts,
				"hasta": w.Ends, "motivo": w.Reason, "excepciones": handles, "semanal": w.Weekly}}.By(c.Actor))
	})
	if err != nil {
		return Window{}, err
	}
	w.Jig, w.Pending = s.push(ctx, p.ID, w.ID)
	s.changed(ctx, p.ID, w, c.Actor.Handle, false)
	return w, nil
}

func (s *Service) changed(ctx context.Context, projectID uuid.UUID, w Window, by string, ended bool) {
	if s.OnChange != nil {
		s.OnChange(ctx, projectID, w, by, ended)
	}
}

// End quita una ventana antes de que acabe, esté rigiendo o por venir.
func (s *Service) End(ctx context.Context, c accounts.Caller, p store.Project, id uuid.UUID) error {
	if !s.manages(ctx, c.Actor, p) {
		return refuseEntregaA(accounts.KindForbidden, textos.EntregaASoloAdmin)
	}
	now := s.Now().UTC()
	gone := Window{ID: id}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var fromOrg bool
		err := tx.QueryRow(ctx, `SELECT COALESCE(org_freeze_org = org_id, false) FROM freeze_windows WHERE id = $1 AND project_id = $2`,
			id, p.ID).Scan(&fromOrg)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if fromOrg {
			return refuseEntregaA(accounts.KindForbidden, textos.EntregaAVentanaDeOrg)
		}
		err = tx.QueryRow(ctx, `UPDATE freeze_windows SET cancelled_at = $3, cancelled_by = $4, jig_removing = true
WHERE id = $1 AND project_id = $2 AND cancelled_at IS NULL AND ends_at > $3 RETURNING trunk, reason, starts_at, ends_at`,
			id, p.ID, now, c.Actor.ID).Scan(&gone.Trunk, &gone.Reason, &gone.Starts, &gone.Ends)
		if errors.Is(err, pgx.ErrNoRows) {
			return refuseEntregaA(accounts.KindNotFound, textos.EntregaAVentanaNoExisteYa)
		}
		if err != nil {
			return err
		}
		return audit.Write(ctx, store.New(tx), audit.Event{OrgID: &p.OrgID, Action: audit.FreezeEnded, ResourceKind: "project",
			ResourceID: p.ID.String(), IP: c.IP, Detail: map[string]any{"ventana": id.String(), "tronco": gone.Trunk, "motivo": gone.Reason}}.By(c.Actor))
	})
	if err == nil {
		s.push(ctx, p.ID, id)
		s.changed(ctx, p.ID, gone, c.Actor.Handle, true)
	}
	return err
}

// OpenPass abre el pase de quien llama para la ventana id: una persona de la excepción, con su sesión en la web y un motivo.
func (s *Service) OpenPass(ctx context.Context, c accounts.Caller, p store.Project, id uuid.UUID, why string) (Pass, error) {
	reason, err := cleanReason(why)
	if err != nil {
		return Pass{}, refuseEntregaADatos(accounts.KindInvalid, func(ctx context.Context) string { return textos.EntregaAPorQueTeSaltas.T(ctx, MaxReason) })
	}
	if s.PassUseless(ctx) {
		return Pass{}, refuseEntregaA(accounts.KindConflict, textos.EntregaASocketLocalPase)
	}
	now := s.Now().UTC()
	out := Pass{Handle: c.Actor.Handle, Reason: reason, Created: now}
	var passID uuid.UUID
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var starts, ends time.Time
		var exempt []uuid.UUID
		err := tx.QueryRow(ctx, `SELECT starts_at, ends_at, exempt FROM freeze_windows
WHERE id = $1 AND project_id = $2 AND cancelled_at IS NULL AND ends_at > $3 FOR SHARE`, id, p.ID, now).Scan(&starts, &ends, &exempt)
		if errors.Is(err, pgx.ErrNoRows) {
			return refuseEntregaA(accounts.KindNotFound, textos.EntregaAVentanaNoExiste)
		}
		if err != nil {
			return err
		}
		if c.Actor.Token != nil || !c.Actor.IsHuman() || !slices.Contains(exempt, c.Actor.ID) ||
			!s.az.Can(ctx, c.Actor, authz.ProjectLand, authz.ProjectRes(p)) {
			return refuseEntregaA(accounts.KindForbidden, textos.EntregaANoEstasEntre)
		}
		if !(Window{Starts: starts, Ends: ends}).Open(now) {
			return refuseEntregaA(accounts.KindConflict, textos.EntregaAVentanaNoEmpezo)
		}
		out.Expires = now.Add(PassTTL)
		if ends.Before(out.Expires) {
			out.Expires = ends
		}
		if err := tx.QueryRow(ctx, `INSERT INTO freeze_passes (project_id, window_id, user_id, reason, created_at, expires_at)
VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`, p.ID, id, c.Actor.ID, reason, now, out.Expires).Scan(&passID); err != nil {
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
	_, out.Pending = s.push(ctx, p.ID, id)
	s.passed(ctx, p.ID, PassEvent{ID: passID, Window: id, Handle: c.Actor.Handle, State: PassOpened, By: c.Actor.Handle, Expires: out.Expires})
	return out, nil
}
