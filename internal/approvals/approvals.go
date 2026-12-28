// Package approvals es la única regla de quién aprueba o rechaza un cambio retenido por una zona de jig. La usan la web
// (Aprobaciones) y la API: una persona autenticada con permiso de aprobar, que no sea quien escribió el cambio ni responda en persona por
// el agente que lo escribió (de un agente de una organización deciden sus dueños y los mantenedores). jighub pasa a jigd el nombre de esa persona (`by` y `human`; por red, el token con su identidad), y eso es la
// constancia de quién decidió; además queda en la auditoría.
package approvals

import (
	"context"
	"errors"
	"hash/maphash"
	"log/slog"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/antes"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/autoria"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Errores que las capas de arriba traducen a respuestas.
var (
	ErrForbidden = idioma.NuevoError(textos.RevisionAgentesAprobErrForbidden)
	ErrOwnChange = idioma.NuevoError(textos.RevisionAgentesAprobErrPropio)
	// ErrNotYours: ver CanWithdraw.
	ErrNotYours = idioma.NuevoError(textos.RevisionAgentesAprobErrNoTuyo)
	// ErrWithdrawn: se retiró antes de que llegara la decisión. Es un ErrDecided.
	ErrWithdrawn error = &withdrawnError{}
	// ErrTrunkClosed: el cambio esperaba en un tronco que se cerró; jig no deja decidir nada en él.
	ErrTrunkClosed = idioma.NuevoError(textos.RevisionAgentesAprobErrTroncoCerrado)
	ErrReason      = idioma.NuevoError(textos.RevisionAgentesAprobErrMotivo)
	ErrNotFound    = idioma.NuevoError(textos.RevisionAgentesAprobErrNoExiste)
	ErrDecided     = idioma.NuevoError(textos.RevisionAgentesAprobErrDecidida)
)

type withdrawnError struct{}

func (e *withdrawnError) Error() string       { return textos.RevisionAgentesAprobErrRetirada.En(idioma.ES) }
func (e *withdrawnError) Texto() idioma.Texto { return textos.RevisionAgentesAprobErrRetirada }
func (e *withdrawnError) Unwrap() error       { return ErrDecided }

// WithdrawReason es el motivo con el que jig guarda una retirada: con él se distingue en la historia de un rechazo de otra
// persona. Decide no lo admite como motivo.
const WithdrawReason = "retirada sin revisarla por quien puso algo en ella" // idioma: no (se guarda en jig y se compara)

// Withdrawn dice si el cambio no entró porque lo retiró quien puso algo en él, no porque alguien lo revisara.
func Withdrawn(a jigd.Approval) bool {
	return a.State == "rejected" && a.Decision != nil && a.Decision.Reason == WithdrawReason
}

// OwnChangeNext es qué hacer con un cambio en el que uno puso algo. Lo dicen la web, la API y la propuesta retenida.
var OwnChangeNext = textos.RevisionAgentesAprobSiguientePaso.En(idioma.ES)

var idRE = regexp.MustCompile(`^A[0-9]{1,9}$`)

// Los motivos que jighub pone al unir nombran la propuesta, y la nota de una versión hecha con una sugerencia, a quien la sugirió.
// En los motivos anteriores va además el título, que escribe cualquiera: solo vale lo que jighub pone al final (y detrás, lo que
// añade jig al injertar), o un título así dejaría sin voto a quien nombre.
var (
	propuestaRE  = regexp.MustCompile(`\(propuesta #([0-9]{1,9}) de @[^ ,()]+(?:, unida por @[^ ,()]+)?\)(?: \(injerto de [^()]*\))*$`)
	sugerenciaRE = regexp.MustCompile(`^Sugerencia de @([^ ]+) en `)
	// El motivo entero de una sugerencia entrada directa al tronco (proposals.ApplySuggestionToChange), con quienes la editaron.
	aplicadaRE = regexp.MustCompile(`^Aplica la sugerencia de @[^ ]+ en .+ \(comentada en @[0-9]+, aplicada por @[^ ,()]+\)((?:, editada por @[^ ,()]+)+)(?: \(injerto de [^()]*\))*$`)
	// El de varias aplicadas de una vez: nombra a quienes las sugirieron o editaron.
	juntasRE = regexp.MustCompile(`^Aplica [0-9]+ sugerencias en .+ \(comentadas en @[0-9]+, aplicadas por @[^ ,()]+\)((?:, con parte de @[^ ,()]+)+)(?: \(injerto de [^()]*\))*$`)
)

// SuggestedBy es quien sugirió lo aplicado en una versión de propuesta, según su nota; vacío si no es una sugerencia.
func SuggestedBy(note string) string {
	if m := sugerenciaRE.FindStringSubmatch(note); m != nil {
		return m[1]
	}
	return ""
}

// Editors son quienes pusieron algo en lo que se entró directo al tronco con ese motivo: quienes editaron la sugerencia o,
// si fueron varias juntas, quienes las sugirieron o editaron.
func Editors(motive string) []string {
	var names []string
	m, sep := aplicadaRE.FindStringSubmatch(motive), ", editada por @" // idioma: no (parte un motivo guardado)
	if m == nil {
		m, sep = juntasRE.FindStringSubmatch(motive), ", con parte de @" // idioma: no (parte un motivo guardado)
	}
	if m != nil {
		for _, part := range strings.Split(m[1], sep) {
			if part != "" {
				names = append(names, part)
			}
		}
	}
	return names
}

// ActsForAuthor dice si account es author (quien propuso) o la persona que responde por el agente que propuso.
func ActsForAuthor(ctx context.Context, q store.Querier, account, author uuid.UUID) (bool, error) {
	if account == uuid.Nil || author == uuid.Nil {
		return false, nil
	}
	if account == author {
		return true, nil
	}
	a, err := q.GetUser(ctx, author)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	return a.Kind == "agent" && a.ResponsibleUserID != nil && *a.ResponsibleUserID == account, nil
}

// deciding pone en fila lo que se decide sobre una misma aprobación: gana lo primero que se registra. jig deja rechazar una
// aprobada que no pudo entrar («blocked»), así que sin esto una retirada a la vez pisaría la aprobación.
//
// Los candados son fijos y se reparten por huella: el número de la aprobación lo escribe quien pide, así que un candado por
// cada uno sería memoria sin tope. La semilla es de este proceso: no se puede elegir con quién chocar.
var (
	deciding     [256]sync.Mutex
	decidingSeed = maphash.MakeSeed()
)

func turnFor(key string) *sync.Mutex {
	return &deciding[maphash.String(decidingSeed, key)%uint64(len(deciding))]
}

func oneAtATime(ctx context.Context, p store.Project, id string) (unlock func()) {
	mu := turnFor(p.JigdProject + "/" + jigd.TrunkOf(ctx) + "/" + id)
	mu.Lock()
	return mu.Unlock
}

// sinCorte suelta ctx de la petición, con plazo propio: una vez mandada la decisión a jig, quien corta no evita que conste.
func sinCorte(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
}

// lost es el error de quien llegó tarde, cuando lo que ya consta es lo contrario de lo que pedía.
func lost(a jigd.Approval) error {
	if Withdrawn(a) {
		return ErrWithdrawn
	}
	return ErrDecided
}

// Result dice cómo quedó la aprobación.
type Result struct {
	ID    string
	State string // approved | landed | rejected | blocked
	By    string // quién decidió, según jigd
	Tx    *uint64
	// Repeated: ya estaba decidida así; no se volvió a decidir.
	Repeated bool
}

// Service decide aprobaciones, en el tronco que fije el ctx (jigd.WithTrunk; sin él, principal). OnDecided, si no es nil, se llama
// tras decidir (cierra los avisos pendientes) con el asunto de la aprobación (Subject).
type Service struct {
	Q         store.Querier
	Authz     *authz.Authorizer
	JD        *jigd.Client
	OnDecided func(ctx context.Context, p store.Project, id string)
	// Gate, si no es nil, vuelve a mirar lo retenido antes de aprobarlo (recheck.go). Quien aprueba lo tiene que poner.
	Gate Gate
	// forgive: se mira sin contar lo que la persona puso solo sugiriendo (excepcion.go).
	forgive bool
}

// ownChange es ErrOwnChange con por qué todavía no puede quien solo sugirió.
type ownChange struct{ why func(context.Context) string }

func (e *ownChange) Error() string                      { return e.why(idioma.Con(context.Background(), "es")) }
func (e *ownChange) Mensaje(ctx context.Context) string { return e.why(ctx) }
func (e *ownChange) Is(target error) bool               { return target == ErrOwnChange }

// withSuggestion deja en la auditoría que se aprobó por la excepción.
func withSuggestion(yes bool, detail map[string]any) map[string]any {
	if yes {
		detail["por_sugerencia"] = true
	}
	return detail
}

// Standing es la relación de una persona con el autor de un cambio retenido.
type Standing struct {
	// Proven: Own por identidad (cuenta, vínculo o una cuenta anterior al carril y al cambio), no solo por el nombre.
	Proven bool
	// Own: lo escribió, o responde en persona por el agente que lo escribió. No puede decidirlo.
	Own bool
	// Responsible es quién responde por el agente («user:<uuid>» u «org:<uuid>»); vacío si el autor no es un agente con cuenta.
	Responsible string
	// Org es la organización responsable del agente, si lo es una organización.
	Org *uuid.UUID
}

// Standing dice en qué relación está actor con un cambio retenido. Es la única respuesta a «¿es parte?»: la usan aprobar y rechazar
// (Decide), los botones de la web y retirar (CanWithdraw, Withdraw). Es parte quien, por sí misma o por un agente suyo (del que
// responde o que ella lanzó, aunque sea de una organización), escribió, sugirió, editó, subió una versión o unió algo de lo
// retenido; si sale de una propuesta, también lo de sus versiones. Se compara siempre por la persona, nunca por la cuenta del
// agente, y todos los nombres pasan por standingOf. Un subagente («sesión/subagente») cuenta como su sesión.
//
// De un agente que responde una organización nadie es «el responsable en persona»: decide quien tenga permiso de aprobar en el
// proyecto (dueños de la organización y mantenedores), que ya lo exige Decide, menos quien es parte.
func (s *Service) Standing(ctx context.Context, p store.Project, actor authz.Actor, a jigd.Approval) (Standing, error) {
	st := Standing{Own: a.Responsible != nil && a.Responsible.ID == "user:"+actor.ID.String()}
	if a.Responsible != nil {
		st.Responsible = a.Responsible.ID
	}
	var held Span
	if a.CreatedMs > 0 {
		held = SpanOf(a.CreatedMs, a.CreatedMs)
	}
	// a.Agent es quien entró el cambio: cuenta quien le dio la credencial con la que pudo hacerlo entonces.
	if a.Agent != "" {
		if err := s.standingOf(ctx, p, actor, a.Agent, &st, held, proof{at: a.CreatedMs}); err != nil {
			return st, err
		}
	}
	// De lo delegado no consta cuándo se escribió: cuenta cualquier credencial.
	if a.Author != "" && a.Author != a.Agent {
		if err := s.standingOf(ctx, p, actor, a.Author, &st, Span{}, proof{at: a.CreatedMs}); err != nil {
			return st, err
		}
	}
	st.Proven = st.Proven || a.Responsible != nil && a.Responsible.ID == "user:"+actor.ID.String()
	if st.Proven {
		return st, nil
	}
	return st, s.contributed(ctx, p, actor, a, &st)
}

// contributed marca como propio el cambio en el que actor puso algo: lo que dicen el motivo y las propuestas de las que sale.
func (s *Service) contributed(ctx context.Context, p store.Project, actor authz.Actor, a jigd.Approval, st *Standing) error {
	numbers := proposalNumbers(a.Motive)
	trunk, byNumber := jigd.TrunkOf(ctx), a.ID
	if trunk != "" { // lo que jighub apunta por número de aprobación es de principal, y cada tronco numera las suyas
		byNumber = noApproval
	}
	rows, err := s.Q.ListProposalContributors(ctx, store.ListProposalContributorsParams{ProjectID: p.ID, Approval: byNumber, Numbers: numbers, Trunk: trunk, Motive: a.Motive})
	if err != nil {
		return err // ante la duda, no se decide
	}
	// true: el nombre lo anotó jighub desde una cuenta. El motivo lo escribe quien entra el cambio y solo prueba como el agente.
	names := map[string]bool{}
	for _, name := range Editors(a.Motive) {
		names[name] = false
	}
	for _, r := range rows {
		s.addRow(ctx, actor, names, r)
	}
	if trunk != "" {
		if err := s.grafted(ctx, p, actor, a, names, st); err != nil {
			return err // ante la duda, no se decide
		}
	}
	return s.addNames(ctx, p, actor, names, a.CreatedMs, st)
}

// proposalNumbers son las propuestas que nombra el motivo que pone jighub al unir.
func proposalNumbers(motive string) []int32 {
	numbers := []int32{}
	for _, m := range propuestaRE.FindAllStringSubmatch(motive, -1) {
		n, _ := strconv.Atoi(m[1])
		numbers = append(numbers, int32(n))
	}
	return numbers
}

// addProposal anota a quienes pusieron algo en una versión de propuesta.
func addProposal(names map[string]bool, by, note string, contributors []string) {
	names[by] = true
	for _, name := range contributors {
		names[name] = true
	}
	if suggested := SuggestedBy(note); suggested != "" {
		names[suggested] = true
	}
}

// addNames suma a st lo que une a actor con quienes pusieron algo (nombre → lo anotó jighub desde una cuenta); at es cuándo se hizo
// el cambio.
func (s *Service) addNames(ctx context.Context, p store.Project, actor authz.Actor, names map[string]bool, at int64, st *Standing) error {
	for name, recorded := range names {
		// Una cuenta anotada por su identificador vale con el nombre que tenga hoy.
		if raw, ok := strings.CutPrefix(name, "user:"); ok {
			id, err := uuid.Parse(raw)
			if err != nil {
				continue
			}
			if id == actor.ID {
				st.Own, st.Proven = true, true
				continue
			}
			u, err := s.Q.GetUser(ctx, id)
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			} else if err != nil {
				return err
			}
			name = u.Handle
		}
		var other Standing
		// No consta cuándo puso cada cosa: cuenta cualquier credencial.
		if err := s.standingOf(ctx, p, actor, name, &other, Span{}, proof{at: at, recorded: recorded}); err != nil {
			return err
		}
		st.Own, st.Proven = st.Own || other.Own, st.Proven || other.Proven
	}
	return nil
}

// Span es el rato en que un agente hizo algo; el valor cero es «alguna vez».
type Span struct{ From, To pgtype.Timestamptz }

// SpanOf es el Span entre dos momentos en milisegundos (los de jig).
func SpanOf(fromMs, toMs int64) Span {
	at := func(ms int64) pgtype.Timestamptz { return pgtype.Timestamptz{Time: time.UnixMilli(ms), Valid: true} }
	return Span{From: at(fromMs), To: at(toMs)}
}

// accountsOf son las cuentas a las que puede referirse un nombre de jig. La vinculada al nombre (internal/autoria) manda; la que
// se llama igual se mira también porque aquí el parecido solo quita permisos: nadie aprueba lo que podría ser suyo. Una cuenta
// borrada sigue siendo la de sus nombres: borrarla no puede sacar del cambio a quien lanzó a ese agente.
func accountsOf(ctx context.Context, q store.Querier, org uuid.UUID, name string) ([]store.User, error) {
	root, _, _ := strings.Cut(name, "/")
	var accounts []store.User
	linked, err := autoria.CuentaDeNombre(ctx, q, org, name, "")
	if err != nil {
		return nil, err
	}
	if linked != nil {
		u, err := q.GetUser(ctx, *linked)
		if err != nil {
			return nil, err
		}
		accounts = append(accounts, u)
	}
	for _, h := range []string{name, root} {
		u, err := antes.User(ctx, q, h)
		if errors.Is(err, pgx.ErrNoRows) {
			// Al borrar la cuenta se le quita el nombre y nadie más puede tomarlo: se busca en los que tuvo (user_handles).
			deleted, err := q.ListDeletedUsersByHandle(ctx, h)
			if err != nil {
				return nil, err
			}
			if len(deleted) == 0 {
				continue
			}
			accounts = append(accounts, deleted...)
			break
		} else if err != nil {
			return nil, err
		}
		accounts = append(accounts, u)
		break
	}
	return accounts, nil
}

// isNamed dice si name, anotado por jig, es actor: con su nombre de ahora o con uno de antes.
func isNamed(ctx context.Context, q store.Querier, name string, actor authz.Actor) bool {
	if name == actor.Handle {
		return true
	}
	u, err := antes.User(ctx, q, name)
	return err == nil && u.ID == actor.ID
}

// Launchers son quienes lanzaron, en ese rato, al agente que jig llama `name`: lo que hizo es también de quien le dio la
// credencial, responda por él una organización u otra persona (un administrador puede crearle un token a un agente ajeno). Vacío
// si `name` no es un agente.
func Launchers(ctx context.Context, q store.Querier, org uuid.UUID, name string, live Span) ([]uuid.UUID, error) {
	accounts, err := accountsOf(ctx, q, org, name)
	if err != nil {
		return nil, err
	}
	var out []uuid.UUID
	for _, u := range accounts {
		if u.Kind != "agent" {
			continue
		}
		ids, err := q.ListAgentLaunchers(ctx, store.ListAgentLaunchersParams{Agent: u.ID, Since: live.From, Until: live.To})
		if err != nil {
			return nil, err
		}
		out = append(out, ids...)
	}
	return out, nil
}

// proof dice qué basta para atribuir un nombre a una cuenta, y no solo para sospecharlo: at es cuándo se hizo el cambio
// (milisegundos; 0, no consta) y recorded que el nombre lo anotó jighub desde una cuenta.
type proof struct {
	at       int64
	recorded bool
}

// provenAccounts son las cuentas a las que un nombre se puede atribuir: la vinculada y la que se llama igual solo si la regla
// del carril lo admite (autoria.DelCarril). Sin fecha del cambio, por el nombre no se atribuye a nadie.
func provenAccounts(ctx context.Context, q store.Querier, p store.Project, name string, pr proof) ([]store.User, error) {
	var accounts []store.User
	linked, err := autoria.CuentaDeNombre(ctx, q, p.OrgID, name, "")
	if err != nil {
		return nil, err
	}
	if linked != nil {
		u, err := q.GetUser(ctx, *linked)
		if err != nil {
			return nil, err
		}
		accounts = append(accounts, u)
	}
	root, _, _ := strings.Cut(name, "/")
	for _, h := range []string{name, root} {
		u, err := antes.User(ctx, q, h)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		} else if err != nil {
			return nil, err
		}
		ok := pr.recorded
		if !ok && pr.at > 0 {
			if ok, err = autoria.DelCarril(ctx, q, p.OrgID, p.ID, name, u, time.UnixMilli(pr.at)); err != nil {
				return nil, err
			}
		}
		if ok {
			accounts = append(accounts, u)
		}
		break
	}
	return accounts, nil
}

// standingOf suma a st lo que une a actor con el nombre `name`: es él, responde por ese agente o lo lanzó (en `live`). Own cuenta
// cualquier parecido, porque solo quita permisos; Proven, Responsible y Org, que dan algo, solo lo de provenAccounts.
func (s *Service) standingOf(ctx context.Context, p store.Project, actor authz.Actor, name string, st *Standing, live Span, pr proof) error {
	root, _, _ := strings.Cut(name, "/")
	st.Own = st.Own || strings.EqualFold(name, actor.Handle) || strings.EqualFold(root, actor.Handle)
	ids, err := Launchers(ctx, s.Q, p.OrgID, name, live)
	if err != nil {
		return err // ante la duda, no se decide
	}
	st.Own = st.Own || slices.Contains(ids, actor.ID)
	accounts, err := accountsOf(ctx, s.Q, p.OrgID, name)
	if err != nil {
		return err // ante la duda, no se decide
	}
	for _, u := range accounts {
		switch {
		case u.Kind != "agent":
			st.Own = st.Own || u.ID == actor.ID
		case u.ResponsibleUserID != nil:
			st.Own = st.Own || *u.ResponsibleUserID == actor.ID
		}
	}
	proven, err := provenAccounts(ctx, s.Q, p, name, pr)
	if err != nil {
		return err
	}
	for _, u := range proven {
		if u.Kind == "agent" {
			launched, err := s.Q.ListAgentLaunchers(ctx, store.ListAgentLaunchersParams{Agent: u.ID, Since: live.From, Until: live.To})
			if err != nil {
				return err
			}
			st.Proven = st.Proven || slices.Contains(launched, actor.ID)
		}
		switch {
		case u.Kind != "agent":
			st.Proven = st.Proven || u.ID == actor.ID
		case u.ResponsibleUserID != nil:
			st.Proven = st.Proven || *u.ResponsibleUserID == actor.ID
			if st.Responsible == "" {
				st.Responsible = "user:" + u.ResponsibleUserID.String()
			}
		case u.ResponsibleOrgID != nil:
			if st.Responsible == "" {
				st.Responsible = "org:" + u.ResponsibleOrgID.String()
			}
			if st.Org == nil {
				st.Org = u.ResponsibleOrgID
			}
		}
	}
	return nil
}

// capacity dice en calidad de qué decide actor, para la auditoría.
func (s *Service) capacity(ctx context.Context, p store.Project, actor authz.Actor, st Standing) string {
	if st.Org != nil {
		if role, err := s.Authz.OrgRole(ctx, actor, *st.Org); err == nil && role == authz.RoleOwner {
			return "dueño de la organización responsable del agente" // idioma: no (se guarda en la auditoría)
		}
	}
	if role, err := s.Authz.ProjectRole(ctx, actor, authz.ProjectRes(p)); err == nil && role == authz.RoleOwner {
		return "dueño del proyecto" // idioma: no (se guarda en la auditoría)
	}
	return "mantenedor del proyecto" // idioma: no (se guarda en la auditoría)
}

// Decide aprueba (approve) o rechaza la aprobación id. Repetir la misma decisión no la cambia y contesta cómo quedó; la contraria
// da ErrDecided. Lee siempre el estado en jigd, no una caché.
func (s *Service) Decide(ctx context.Context, actor authz.Actor, p store.Project, id string, approve bool, reason, ip string) (Result, error) {
	if !actor.IsHuman() || !s.Authz.Can(ctx, actor, authz.ProjectApprove, authz.ProjectRes(p)) {
		return Result{}, ErrForbidden
	}
	if !idRE.MatchString(id) {
		return Result{}, ErrNotFound
	}
	ctx = jigd.WithIdentity(ctx, jigd.Identity{Handle: actor.Handle}) // por red, el token lleva a quien decide
	defer oneAtATime(ctx, p, id)()
	a, err := s.JD.Approval(ctx, p.JigdProject, id)
	if jigd.IsNotFound(err) {
		return Result{}, ErrNotFound
	} else if err != nil {
		return Result{}, err
	}
	st, err := s.Standing(ctx, p, actor, a)
	if err != nil {
		return Result{}, err
	}
	// La excepción es solo para aprobar (excepcion.go). La propuesta que espera se busca antes de decidir: al entrar se borra.
	bySuggestion, proposal := false, int32(0)
	if st.Own {
		if !approve || !a.Pending() {
			return Result{}, ErrOwnChange
		}
		x, err := s.ZoneException(ctx, p, actor, a)
		if err != nil {
			return Result{}, err
		}
		if !x.Allowed {
			why, err := s.Why(ctx, p, x, s.Authz.Can(ctx, actor, authz.OrgRead, authz.OrgRes(p.OrgID)))
			if err != nil {
				return Result{}, err
			}
			if why == nil {
				return Result{}, ErrOwnChange
			}
			return Result{}, &ownChange{why}
		}
		waiting, err := s.Q.ListPendingProposals(ctx, p.ID)
		if err != nil {
			return Result{}, err
		}
		for _, pr := range waiting {
			if pr.PendingApproval != nil && *pr.PendingApproval == id {
				bySuggestion, proposal = true, pr.Number
			}
		}
		if !bySuggestion { // la excepción es de una propuesta: sin ella no hay dónde dejarlo dicho
			return Result{}, ErrOwnChange
		}
	}
	if !a.Pending() {
		s.settlePulled(ctx, p, id, a)
		done := approve && (a.State == "approved" || a.State == "landed") || !approve && a.State == "rejected" && !Withdrawn(a)
		if !done {
			return Result{}, lost(a)
		}
		out := resultOf(a)
		out.Repeated = true
		return out, nil
	}
	reason = strings.TrimSpace(reason)
	if !approve && (reason == "" || reason == WithdrawReason || len([]rune(reason)) > 1000) {
		return Result{}, ErrReason
	}
	if approve && s.Gate != nil {
		g, err := s.Gate(ctx, p, a)
		if err != nil {
			return Result{}, err
		}
		if g.Release != nil {
			defer g.Release()
		}
		if g.Why != "" {
			return Result{}, s.refuse(ctx, actor, p, a, g, ip)
		}
	}
	ctx, cancel := sinCorte(ctx)
	defer cancel()
	action := "approval.approve"
	if approve {
		_, err = s.JD.Approve(ctx, p.JigdProject, id, actor.Handle)
	} else {
		action = "approval.reject"
		_, err = s.JD.Reject(ctx, p.JigdProject, id, actor.Handle, reason)
	}
	result := audit.OK
	if err != nil {
		result = audit.Failed
	}
	audit.New(s.Q).Log(ctx, audit.Event{OrgID: &p.OrgID, Action: action, ResourceKind: "approval", ResourceID: p.Slug + "/" + Subject(jigd.TrunkOf(ctx), id), Result: result, IP: ip,
		Detail: onTrunk(ctx, withSuggestion(bySuggestion, map[string]any{"proyecto": p.Slug, "agente": a.Agent, "zonas": a.Zones(), "calidad": s.capacity(ctx, p, actor, st), "responsable": st.Responsible}))}.By(actor))
	switch {
	case jigd.IsOwnApproval(err):
		return Result{}, ErrOwnChange
	case jigd.IsClosedTrunk(err):
		return Result{}, ErrTrunkClosed
	case err != nil:
		// jig registró antes lo contrario (desde otro proceso o su CLI): se dice eso, no su error.
		if now, rerr := s.JD.Approval(ctx, p.JigdProject, id); rerr == nil && (approve && now.State == "rejected" || !approve && (now.State == "approved" || now.State == "landed")) {
			s.settlePulled(ctx, p, id, now)
			return Result{}, lost(now)
		}
		return Result{}, err
	}
	if bySuggestion {
		if err := s.Q.SetProposalZoneSuggester(ctx, store.SetProposalZoneSuggesterParams{ProjectID: p.ID, Number: proposal, Account: actor.ID}); err != nil {
			slog.ErrorContext(ctx, "no se pudo apuntar que aprobó quien sugirió", "proyecto", p.ID, "propuesta", proposal, "error", err)
		}
	}
	if s.OnDecided != nil {
		s.OnDecided(ctx, p, Subject(jigd.TrunkOf(ctx), id))
	}
	// Si otra persona decidió a la vez, jigd contesta bien sin cambiar nada: se relee para decir quién decidió de verdad.
	after, err := s.JD.Approval(ctx, p.JigdProject, id)
	if err != nil {
		state := "approved"
		if !approve {
			state = "rejected"
		}
		return Result{ID: id, State: state, By: actor.Handle}, nil
	}
	s.settlePulled(ctx, p, id, after)
	if Withdrawn(after) {
		return Result{}, ErrWithdrawn
	}
	return resultOf(after), nil
}

// settlePulled pone al día, al decidir y no cuando alguien mire, lo apuntado de algo traído del original que una zona retenía
// (internal/proposals/aldia.go): si entró, con su @N, y desde ahí quien escribió en el original no da el visto bueno a lo suyo
// (landed.go); si se rechazó o se retiró se borra, o su motivo seguiría quitando ese derecho en cambios que no son este.
func (s *Service) settlePulled(ctx context.Context, p store.Project, id string, a jigd.Approval) {
	if jigd.TrunkOf(ctx) != "" { // lo traído del original entra en principal, y allí se numera lo apuntado
		return
	}
	var err error
	switch {
	case a.Tx != nil:
		err = s.Q.SetUpstreamPullTxByApproval(ctx, store.SetUpstreamPullTxByApprovalParams{ProjectID: p.ID, Approval: id, Tx: int64(*a.Tx)})
	case a.State == "rejected":
		err = s.Q.DeleteUpstreamPullByApproval(ctx, store.DeleteUpstreamPullByApprovalParams{ProjectID: p.ID, Approval: id})
	}
	if err != nil { // la decisión ya está tomada; queda para cuando alguien mire el derivado
		slog.ErrorContext(ctx, "no se pudo poner al día lo apuntado de lo traído", "proyecto", p.ID, "aprobación", id, "error", err)
	}
}

// CanWithdraw dice si actor puede retirar lo retenido mientras esté pendiente. Retirar no es revisar: solo evita que entre.
// Un agente, con su token, solo lo que él mismo dejó retenido (ownHeld). Una persona, siempre con su sesión (nunca con un token) y
// sin haber perdido de vista el proyecto:
//   - quien propuso, o responde por el agente que propuso, aunque no pueda escribir;
//   - cualquier otro que no pueda aprobarlo porque es en parte suyo, solo si puede escribir en el proyecto y lo suyo está
//     probado (Standing.Proven): un nombre registrado con el carril ya andando deja sin aprobar, pero no deja retirar.
func (s *Service) CanWithdraw(ctx context.Context, p store.Project, actor authz.Actor, a jigd.Approval) (bool, error) {
	if !a.Pending() || !s.mayAsk(ctx, p, actor) {
		return false, nil
	}
	return s.mayWithdraw(ctx, p, actor, a)
}

// mayAsk dice si actor puede pedir una retirada: una persona con su sesión o un agente con su token, y sin haber perdido de vista el
// proyecto.
func (s *Service) mayAsk(ctx context.Context, p store.Project, actor authz.Actor) bool {
	return !actor.IsAnonymous() && actor.IsHuman() == (actor.Token == nil) && s.Authz.Can(ctx, actor, authz.ProjectPropose, authz.ProjectRes(p))
}

// mayWithdraw es la parte de CanWithdraw que depende de qué puso actor en el cambio.
func (s *Service) mayWithdraw(ctx context.Context, p store.Project, actor authz.Actor, a jigd.Approval) (bool, error) {
	if !actor.IsHuman() {
		return s.ownHeld(ctx, p, actor.ID, a)
	}
	if jigd.TrunkOf(ctx) == "" { // las aprobaciones de una propuesta son las de principal
		rows, err := s.Q.ListPendingProposals(ctx, p.ID)
		if err != nil {
			return false, err
		}
		for _, pr := range rows {
			if pr.PendingApproval == nil || *pr.PendingApproval != a.ID || pr.AuthorID == nil {
				continue
			}
			if ok, err := ActsForAuthor(ctx, s.Q, actor.ID, *pr.AuthorID); ok || err != nil {
				return ok, err
			}
		}
	}
	if !s.Authz.Can(ctx, actor, authz.ProjectLand, authz.ProjectRes(p)) {
		return false, nil
	}
	st, err := s.Standing(ctx, p, actor, a)
	return err == nil && st.Proven, err
}

// Withdraw retira lo retenido por una zona (ver CanWithdraw): en jig queda como no aprobado, a nombre de quien lo retiró. No cuenta
// como revisión, no toca lo que otra persona ya decidió ni las aprobaciones de otras versiones.
func (s *Service) Withdraw(ctx context.Context, actor authz.Actor, p store.Project, id, ip string) (Result, error) {
	if !s.mayAsk(ctx, p, actor) {
		return Result{}, ErrNotYours
	}
	if !idRE.MatchString(id) {
		return Result{}, ErrNotFound
	}
	ctx = jigd.WithIdentity(ctx, jigd.Identity{Handle: actor.Handle})
	defer oneAtATime(ctx, p, id)()
	a, err := s.JD.Approval(ctx, p.JigdProject, id)
	if jigd.IsNotFound(err) {
		return Result{}, ErrNotFound
	} else if err != nil {
		return Result{}, err
	}
	// Quien ya lo retiró puede repetirlo: la propuesta dejó de esperar y puede no constar ya qué puso en ella.
	repeats := Withdrawn(a) && isNamed(ctx, s.Q, a.Decision.By, actor)
	// Por red jig apunta la decisión a la persona del token, no al agente: a un agente le vale que lo retirado sea suyo.
	if !repeats && !actor.IsHuman() && Withdrawn(a) {
		if repeats, err = s.ownHeld(ctx, p, actor.ID, a); err != nil {
			return Result{}, err
		}
	}
	if repeats {
		s.settlePulled(ctx, p, id, a)
		out := resultOf(a)
		out.Repeated = true
		return out, nil
	}
	// Antes que de quién es: la propuesta ya decidida no dice quién la propuso, y a quien llega tarde se le dice eso.
	if !a.Pending() {
		s.settlePulled(ctx, p, id, a)
		return Result{}, ErrDecided
	}
	if mine, err := s.mayWithdraw(ctx, p, actor, a); err != nil {
		return Result{}, err
	} else if !mine {
		return Result{}, ErrNotYours
	}
	ctx, cancel := sinCorte(ctx)
	defer cancel()
	_, err = s.JD.Withdraw(ctx, p.JigdProject, id, actor.Handle, WithdrawReason)
	result := audit.OK
	if err != nil {
		result = audit.Failed
	}
	audit.New(s.Q).Log(ctx, audit.Event{OrgID: &p.OrgID, Action: "approval.withdraw", ResourceKind: "approval", ResourceID: p.Slug + "/" + Subject(jigd.TrunkOf(ctx), id), Result: result, IP: ip,
		Detail: onTrunk(ctx, map[string]any{"proyecto": p.Slug, "agente": a.Agent, "zonas": a.Zones()})}.By(actor))
	if jigd.IsClosedTrunk(err) {
		return Result{}, ErrTrunkClosed
	}
	// Se relee siempre: si otra persona decidió a la vez, lo suyo manda.
	after, rerr := s.JD.Approval(ctx, p.JigdProject, id)
	if rerr == nil {
		s.settlePulled(ctx, p, id, after)
	}
	switch {
	// A un agente, por red, jig le apunta la retirada a la persona de su token: si jig la aceptó y quedó retirada, es esta.
	case rerr == nil && !after.Pending() && !(Withdrawn(after) && (isNamed(ctx, s.Q, after.Decision.By, actor) || !actor.IsHuman() && err == nil)):
		return Result{}, ErrDecided
	case err != nil:
		return Result{}, err
	}
	if s.OnDecided != nil {
		s.OnDecided(ctx, p, Subject(jigd.TrunkOf(ctx), id))
	}
	if rerr != nil {
		return Result{ID: id, State: "rejected", By: actor.Handle}, nil
	}
	return resultOf(after), nil
}

func resultOf(a jigd.Approval) Result {
	r := Result{ID: a.ID, State: a.State, Tx: a.Tx}
	if a.Decision != nil {
		r.By = a.Decision.By
	}
	return r
}
