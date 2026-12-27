package oauthsrv

// Lo que hace la persona: buscar la petición por el código que escribió, aprobarla o rechazarla, y ver y revocar sus sesiones de
// máquina. Aprobar exige además «Confirma que eres tú» (internal/web).

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/runners"
	"jighub/internal/secret"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tokens"
	"jighub/internal/tope"
)

// Topes de intentos de acertar un código, en ventanas de guessWindow. Un acierto no gasta.
const (
	guessWindow     = 15 * time.Minute
	guessPerAccount = 10
	guessPerIP      = 30
)

// ErrTooManyGuesses es haber probado demasiados códigos. FindDevice lo devuelve dentro de un guessesSpent.
var ErrTooManyGuesses = refuse(accounts.KindForbidden, textos.CuentasConectarDemasiadosCodigos)

// guessesSpent es ErrTooManyGuesses diciendo qué tope es y cuándo vuelve a caber: errors.Is encuentra ErrTooManyGuesses y
// errors.As, el *accounts.Error de tipo KindRate.
type guessesSpent struct {
	e    *accounts.Error
	text idioma.Con2[int32, string]
	max  int32
	wait string
}

func (g guessesSpent) Error() string   { return g.e.Msg }
func (g guessesSpent) Unwrap() []error { return []error{g.e, ErrTooManyGuesses} }

// Mensaje es el aviso con sus cifras en el idioma de ctx.
func (g guessesSpent) Mensaje(ctx context.Context) string { return g.text.T(ctx, g.max, g.wait) }

// refusal es un *accounts.Error que la web enseña en el idioma de quien mira; errors.As sigue encontrando el
// *accounts.Error y su mensaje sigue en español.
type refusal struct {
	e    *accounts.Error
	text idioma.Texto
}

func (r *refusal) Error() string       { return r.e.Msg }
func (r *refusal) Unwrap() error       { return r.e }
func (r *refusal) Texto() idioma.Texto { return r.text }

func refuse(kind accounts.Kind, text idioma.Texto) error {
	return &refusal{&accounts.Error{Kind: kind, Msg: text.En(idioma.ES)}, text}
}

// agentWithoutProjects es el «no» de un agente que no alcanza nada de lo marcado.
type agentWithoutProjects struct {
	e      *accounts.Error
	handle string
}

func (a agentWithoutProjects) Error() string { return a.e.Msg }
func (a agentWithoutProjects) Unwrap() error { return a.e }

// Mensaje es el aviso en el idioma de ctx.
func (a agentWithoutProjects) Mensaje(ctx context.Context) string {
	return textos.CuentasConectarAgenteSinProyectos.T(ctx, a.handle)
}

// ErrNoSuchCode es un código que no existe, venció o ya se decidió; no se distingue.
var ErrNoSuchCode = refuse(accounts.KindNotFound, textos.CuentasConectarCodigoNoExiste)

// MachinePermissions son los permisos que se pueden dar a `jig login`, en el orden en que se ofrecen.
var MachinePermissions = []authz.Action{authz.ProjectRead, authz.ProjectLand}

// TerminalPermissions son los permisos de proyecto que se pueden dar al programa de terminal, en el orden en que se ofrecen.
// Leer el proyecto y la cuenta propia (avisos) van siempre.
var TerminalPermissions = []authz.Action{authz.ProjectRead, authz.ProjectComment, authz.ProjectPropose, authz.ProjectLand, authz.ProjectApprove, authz.ProjectCreate, authz.ProjectSettings,
	authz.ProjectChecks, authz.ProjectRename, authz.ProjectArchive, authz.ProjectExport, authz.ProjectVisibility,
	authz.ProjectTasksRun, authz.ProjectDeploy, authz.OrgRead, authz.OrgProjectCreate,
	authz.IssuesExport, authz.IssuesImport, authz.UserNotifications, authz.UserCommunity,
	authz.OrgCollections, authz.UserProfile,
	authz.OrgInvites, authz.ProjectInvites, authz.OrgProperties, authz.AccountSessions, authz.OrgExport, authz.OrgTeams, authz.OrgAnnounce, authz.UserBlocks,
	authz.UserNotifySettings}

func marshalJWK(k tokens.JWK) ([]byte, error) { return json.Marshal(k) }

// Fingerprint es la forma corta de la huella de una clave, para compararla a ojo con la que enseñe la máquina.
func Fingerprint(jkt string) string {
	if len(jkt) < 16 {
		return jkt
	}
	return jkt[:4] + " " + jkt[4:8] + " " + jkt[8:12] + " " + jkt[12:16]
}

// DeviceRequest es una petición de entrada pendiente, como se le enseña a quien la va a decidir.
type DeviceRequest struct {
	Runner      bool
	Terminal    bool   // el programa de terminal: actúa sobre la API en nombre de la persona
	Machine     string // lo que la máquina dice de sí misma: no está comprobado
	MachineOS   string
	AgentHint   string
	IP          string
	Fingerprint string
	Created     time.Time
	Expires     time.Time

	id       uuid.UUID
	appID    uuid.UUID
	jkt      string
	jwk      []byte
	audience string
}

// FindDevice busca la petición pendiente de un código escrito por la persona. Cuenta los intentos fallidos por cuenta y por
// dirección en la base.
func (s *Service) FindDevice(ctx context.Context, c accounts.Caller, raw string) (DeviceRequest, error) {
	var zero DeviceRequest
	if err := runners.Person(c); err != nil {
		return zero, err
	}
	code, ok := NormalizeUserCode(raw)
	if !ok {
		return zero, refuse(accounts.KindInvalid, textos.CuentasConectarCodigoOchoLetras)
	}
	window := pgtype.Timestamptz{Time: s.now().UTC().Truncate(guessWindow), Valid: true}
	limits := []struct {
		key  string
		max  int32
		text idioma.Con2[int32, string]
	}{{"u:" + c.Actor.ID.String(), guessPerAccount, textos.CuentasConectarDemasiadosConCuenta},
		{"ip:" + tope.OriginKey(c.IP), guessPerIP, textos.CuentasConectarDemasiadosConexion}}
	for _, l := range limits {
		n, err := s.q.CountDeviceAttempt(ctx, store.CountDeviceAttemptParams{Key: l.key, WindowStart: window})
		if err != nil {
			return zero, err
		}
		if n > l.max {
			retry := max(window.Time.Add(guessWindow).Sub(s.now()), time.Second)
			wait := tope.Wait(retry)
			msg := l.text.T(idioma.Con(ctx, string(idioma.ES)), l.max, wait)
			return zero, guessesSpent{e: &accounts.Error{Kind: accounts.KindRate, Retry: retry, Msg: msg}, text: l.text, max: l.max, wait: wait}
		}
	}
	row, err := s.q.GetPendingDeviceCode(ctx, secret.Hash(code))
	if errors.Is(err, pgx.ErrNoRows) {
		return zero, ErrNoSuchCode
	}
	if err != nil {
		return zero, err
	}
	for _, l := range limits {
		if err := s.q.RefundDeviceAttempt(ctx, store.RefundDeviceAttemptParams{Key: l.key, WindowStart: window}); err != nil {
			return zero, err
		}
	}
	return DeviceRequest{Runner: row.AppClientID == ClientRunner, Terminal: row.AppClientID == ClientTerminal, Machine: row.Machine, MachineOS: row.MachineOs, AgentHint: row.AgentHint,
		IP: row.Ip, Fingerprint: Fingerprint(row.Jkt), Created: row.CreatedAt.Time, Expires: row.ExpiresAt.Time,
		id: row.ID, appID: row.AppID, jkt: row.Jkt, jwk: row.PublicJwk, audience: row.Audience}, nil
}

// MyAgents son los agentes activos en cuyo nombre la persona puede conectar una máquina: los suyos y los de las organizaciones
// donde puede gestionarlos.
func (s *Service) MyAgents(ctx context.Context, actor authz.Actor) ([]store.User, error) {
	list, err := s.q.ListAgentsOfUser(ctx, &actor.ID)
	if err != nil {
		return nil, err
	}
	orgs, err := s.q.ListOrgsForUser(ctx, actor.ID)
	if err != nil {
		return nil, err
	}
	var ids []uuid.UUID
	for _, o := range orgs {
		ids = append(ids, o.ID)
	}
	if len(ids) > 0 {
		ofOrgs, err := s.q.ListAgentsOfOrgs(ctx, ids)
		if err != nil {
			return nil, err
		}
		list = append(list, ofOrgs...)
	}
	return slices.DeleteFunc(list, func(a store.User) bool {
		return a.DisabledAt.Valid || !s.az.Can(ctx, actor, authz.AgentManage, authz.AgentRes(a))
	}), nil
}

// DeviceApproval es lo que la persona marcó.
type DeviceApproval struct {
	Code       string
	AgentID    uuid.UUID // uuid.Nil: en nombre propio
	Scopes     []string
	All        bool // todos los proyectos a los que tenga acceso
	ProjectIDs []uuid.UUID
	RunnerName string
}

// Approved es lo que quedó aprobado.
type Approved struct {
	Runner   bool
	Terminal bool   // el programa de terminal
	Name     string // del runner, o de la máquina
	As       string // cuenta en cuyo nombre actúa
	Scopes   []string
	Grant    uuid.UUID
	Pending  bool // la máquina todavía no recogió su sesión (siempre al aprobar)
	Left     int  // proyectos que no caben en el token de la máquina (tokens.MaxTokenBytes)
}

func badInput(text idioma.Texto) error { return refuse(accounts.KindInvalid, text) }

// badScope es el error de machineScopes como algo que corregir, sin perder su traducción.
func badScope(err error) error {
	var translated interface{ Texto() idioma.Texto }
	if errors.As(err, &translated) {
		return badInput(translated.Texto())
	}
	return &accounts.Error{Kind: accounts.KindInvalid, Msg: err.Error()}
}

// ApproveDevice aprueba una petición: crea la sesión de la máquina (y el runner, si lo es) en una transacción con su auditoría.
// El permiso nunca supera al de quien aprueba.
func (s *Service) ApproveDevice(ctx context.Context, c accounts.Caller, in DeviceApproval) (Approved, error) {
	var zero Approved
	req, err := s.FindDevice(ctx, c, in.Code)
	if err != nil {
		return zero, err
	}
	grant := store.CreateMachineGrantParams{AppID: req.appID, UserID: c.Actor.ID, Jkt: req.jkt, ApprovedBy: &c.Actor.ID,
		Machine: req.Machine, MachineOs: req.MachineOS, Resource: req.audience}
	out := Approved{Runner: req.Runner, Terminal: req.Terminal, As: c.Actor.Handle, Name: req.Machine, Pending: true}
	var runner runners.NewRunner
	orgs := map[uuid.UUID]bool{}
	var agentOrg *uuid.UUID
	if req.Runner {
		if in.AgentID != uuid.Nil {
			return zero, badInput(textos.CuentasConectarRunnerEsTuyo)
		}
		org, projects, err := s.Runners.Pick(ctx, c.Actor, in.ProjectIDs)
		if err != nil {
			return zero, err
		}
		name, err := runners.CleanName(in.RunnerName)
		if err != nil {
			return zero, err
		}
		runner = runners.NewRunner{Org: org, Projects: projects, Name: name, JKT: req.jkt, JWK: req.jwk, OS: req.MachineOS}
		grant.Scopes, out.Name, out.Scopes = []string{"run"}, name, []string{"run"}
		orgs[org] = true
	} else if req.Terminal {
		if in.AgentID != uuid.Nil {
			return zero, badInput(textos.CuentasConectarTerminalComoTu)
		}
		grant.Scopes = []string{string(authz.UserRead)}
		for _, p := range TerminalPermissions {
			if p == authz.ProjectRead || slices.Contains(in.Scopes, string(p)) {
				grant.Scopes = append(grant.Scopes, string(p))
			}
		}
		if err := s.pickProjects(ctx, c.Actor, in, &grant, orgs); err != nil {
			return zero, err
		}
		out.Scopes = grant.Scopes
	} else {
		for _, p := range MachinePermissions {
			if p == authz.ProjectRead || slices.Contains(in.Scopes, string(p)) {
				grant.Scopes = append(grant.Scopes, string(p))
			}
		}
		if in.AgentID != uuid.Nil {
			agent, err := s.q.GetUser(ctx, in.AgentID)
			if err != nil || agent.Kind != "agent" || agent.DisabledAt.Valid || !s.az.Can(ctx, c.Actor, authz.AgentManage, authz.AgentRes(agent)) {
				return zero, refuse(accounts.KindForbidden, textos.CuentasConectarNoRespondes)
			}
			grant.UserID, out.As, agentOrg = agent.ID, agent.Handle, agent.ResponsibleOrgID
		}
		if err := s.pickProjects(ctx, c.Actor, in, &grant, orgs); err != nil {
			return zero, err
		}
		ctx, errAntes := s.Devices.Antes(ctx) // se firma abajo para ver qué cabe (tokens/registro.go)
		if errAntes != nil {
			return zero, errAntes
		}
		account, effective, err := s.machineScopes(ctx, uuid.Nil, grant.UserID, c.Actor.ID, grant.Scopes, grant.ProjectIds, time.Now())
		if err != nil {
			return zero, badScope(err)
		}
		if len(effective) == 0 {
			if in.AgentID != uuid.Nil {
				msg := textos.CuentasConectarAgenteSinProyectos.T(idioma.Con(ctx, string(idioma.ES)), out.As)
				return zero, agentWithoutProjects{&accounts.Error{Kind: accounts.KindInvalid, Msg: msg}, out.As}
			}
			if !in.All {
				return zero, badInput(textos.CuentasConectarSeleccionNada)
			}
			// «Todos» sin proyectos todavía: se guarda. El token sale sin alcance, que en jig no concede nada, y cada proyecto entra
			// al renovarlo (jig lo renueva solo cuando le falta un alcance).
		}
		_, claims, err := s.Devices.AccountToken(ctx, account, c.Actor.ID, ClientJig, req.audience, req.jkt, effective)
		if err != nil {
			return zero, err
		}
		out.Left = tokens.ProjectsIn(effective) - tokens.ProjectsIn(strings.Fields(claims.Scope))
		out.Scopes = effective
	}

	lock := slices.Collect(maps.Keys(orgs))
	if in.AgentID != uuid.Nil && agentOrg != nil {
		lock = append(lock, *agentOrg)
	}
	err = s.tx(ctx, func(q *store.Queries) error {
		// El cerrojo de acceso y, con él, otra vez: que no estén sacando a la persona de lo que aprueba.
		if err := accounts.LockAccess(ctx, q, lock, nil, c.Actor.ID, in.AgentID); err != nil {
			return err
		}
		if err := stillApproves(ctx, q, c.Actor, req.Runner, in.AgentID, runner.Projects, grant.ProjectIds); err != nil {
			return err
		}
		if _, err := q.LockPendingDeviceCode(ctx, req.id); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNoSuchCode
			}
			return err
		}
		detail := map[string]any{"máquina": req.Machine, "como": out.As, "permisos": grant.Scopes, "ip_máquina": req.IP, "clave": req.jkt, // idioma: no
			"todo": !req.Runner && in.All}
		if req.Runner {
			r, err := s.Runners.Register(ctx, q, c, runner)
			if err != nil {
				return err
			}
			grant.RunnerID = &r.ID
			detail["runner"] = r.Name
		}
		g, err := q.CreateMachineGrant(ctx, grant)
		if err != nil {
			return err
		}
		out.Grant = g.ID
		if err := q.DecideDeviceCode(ctx, store.DecideDeviceCodeParams{ID: req.id, State: "approved", DecidedBy: &c.Actor.ID, GrantID: &g.ID}); err != nil {
			return err
		}
		ev := audit.Event{Action: audit.DeviceApproved, ResourceKind: "device", ResourceID: g.ID.String(), IP: c.IP, Detail: detail}.By(c.Actor)
		if len(orgs) == 0 {
			return audit.Write(ctx, q, ev)
		}
		for id := range orgs { // una línea por organización, para que la auditoría de cada una lo vea
			id := id
			ev.OrgID = &id
			if err := audit.Write(ctx, q, ev); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil {
		accounts.MailPendingApproval(ctx, s.q, out.Grant)
	}
	return out, err
}

// pickProjects pone en la sesión los proyectos marcados, todos visibles para quien aprueba, y anota sus organizaciones. Con
// «Todos» no limita.
func (s *Service) pickProjects(ctx context.Context, actor authz.Actor, in DeviceApproval, grant *store.CreateMachineGrantParams, orgs map[uuid.UUID]bool) error {
	if in.All {
		return nil
	}
	if len(in.ProjectIDs) == 0 {
		return badInput(textos.CuentasConectarMarcaUnProyecto)
	}
	mine, err := s.az.VisibleProjects(ctx, actor)
	if err != nil {
		return err
	}
	byID := map[uuid.UUID]store.Project{}
	for _, p := range mine {
		byID[p.ID] = p
	}
	for _, id := range in.ProjectIDs {
		p, ok := byID[id]
		if !ok {
			return refuse(accounts.KindForbidden, textos.CuentasConectarSoloProyectosQueVes)
		}
		if !slices.Contains(grant.ProjectIds, id) {
			grant.ProjectIds = append(grant.ProjectIds, id)
			orgs[p.OrgID] = true
		}
	}
	return nil
}

// DenyDevice rechaza una petición: la máquina recibe `access_denied`.
func (s *Service) DenyDevice(ctx context.Context, c accounts.Caller, code string) error {
	req, err := s.FindDevice(ctx, c, code)
	if err != nil {
		return err
	}
	return s.tx(ctx, func(q *store.Queries) error {
		// Con la petición tomada, como al aprobar: de las dos decisiones a la vez solo vale la primera.
		if _, err := q.LockPendingDeviceCode(ctx, req.id); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNoSuchCode
			}
			return err
		}
		if err := q.DecideDeviceCode(ctx, store.DecideDeviceCodeParams{ID: req.id, State: "denied", DecidedBy: &c.Actor.ID}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{Action: audit.DeviceDenied, ResourceKind: "device", ResourceID: req.id.String(), IP: c.IP,
			Detail: map[string]any{"máquina": req.Machine, "ip_máquina": req.IP, "clave": req.jkt}}.By(c.Actor)) // idioma: no
	})
}

// MachinesOf son las sesiones de `jig login` de quien pide: las que aprobó y las que actúan en su nombre o el de sus agentes.
func (s *Service) MachinesOf(ctx context.Context, c accounts.Caller) ([]store.ListMachineGrantsRow, error) {
	if err := runners.Person(c); err != nil {
		return nil, err
	}
	return s.q.ListMachineGrants(ctx, &c.Actor.ID)
}

// RevokeMachine cierra una sesión de máquina: no se renueva más. El token que ya tiene vale como mucho 5 minutos.
func (s *Service) RevokeMachine(ctx context.Context, c accounts.Caller, id uuid.UUID) error {
	if err := runners.Person(c); err != nil {
		return err
	}
	missing := refuse(accounts.KindNotFound, textos.CuentasConectarSesionYaRevocada)
	g, err := s.q.GetOAuthGrant(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return missing
	}
	if err != nil {
		return err
	}
	if g.Jkt == "" || g.RunnerID != nil || g.RevokedAt.Valid {
		return missing
	}
	mine := g.UserID == c.Actor.ID || g.ApprovedBy != nil && *g.ApprovedBy == c.Actor.ID
	if !mine {
		u, err := s.q.GetUser(ctx, g.UserID)
		if err != nil {
			return err
		}
		if u.Kind != "agent" || !s.az.Can(ctx, c.Actor, authz.AgentManage, authz.AgentRes(u)) {
			return missing
		}
	}
	return s.tx(ctx, func(q *store.Queries) error {
		if _, err := q.RevokeOAuthGrant(ctx, store.RevokeOAuthGrantParams{ID: id, RevokedBy: &c.Actor.ID, RevokedReason: "revocada en jighub"}); err != nil { // idioma: no
			return err
		}
		if err := q.RevokeOAuthTokensOfGrant(ctx, id); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{Action: audit.DeviceRevoked, ResourceKind: "device", ResourceID: id.String(), IP: c.IP,
			Detail: map[string]any{"máquina": strings.TrimSpace(g.Machine)}}.By(c.Actor)) // idioma: no
	})
}

// stillApproves comprueba, con las consultas de la transacción de q, que quien aprueba sigue pudiendo lo que aprueba.
func stillApproves(ctx context.Context, q *store.Queries, actor authz.Actor, runner bool, agentID uuid.UUID, runnerProjects []store.Project, projects []uuid.UUID) error {
	gone := refuse(accounts.KindForbidden, textos.CuentasConectarAccesoCambio)
	if ok, err := accounts.Active(ctx, q, actor.ID); err != nil {
		return err
	} else if !ok {
		return gone
	}
	if runner {
		az := authz.New(q)
		for _, p := range runnerProjects {
			if !az.Can(ctx, actor, authz.ProjectSettings, authz.ProjectRes(p)) {
				return gone
			}
		}
		return nil
	}
	if agentID != uuid.Nil {
		agent, err := q.GetUser(ctx, agentID)
		if err != nil {
			return err
		}
		if agent.DisabledAt.Valid || !authz.New(q).Can(ctx, actor, authz.AgentManage, authz.AgentRes(agent)) {
			return gone
		}
	}
	return stillReaches(ctx, q, actor, nil, projects)
}
