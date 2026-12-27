package proposals

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tokens"
	"jighub/internal/tope"
)

// «Unir cuando pase» (docs/diseno/UNIR-CUANDO-PASE.md). Quien puede unir deja pedida la unión de la versión que vio; cuando su
// verificación previa queda en verde, la une MergeSeen, el mismo camino que el botón «Unir», con su cuenta y, si lo pidió con un
// token o desde una aplicación conectada, con ese alcance. Aquí no se decide ningún permiso que allí no se decida otra vez.

// AutoMerge es la petición viva de una propuesta.
type AutoMerge struct {
	Rev    int
	By     uuid.UUID
	Handle string
	Since  time.Time
}

// AutoMergeRequest es con qué se pide.
type AutoMergeRequest struct {
	Version int                 // la que quien lo pide tenía delante
	Title   string              // y su título
	Closes  []issues.Confirmado // los `fixes` que dejó marcados
	Actor   authz.Actor         // con Token si la petición vino con uno
	Session *uuid.UUID          // la sesión web con la que se pidió
}

// autoWiring es lo que pone quien arranca el servicio: proposals no conoce la cola, las sesiones ni los issues.
type autoWiring struct {
	queue   func(ctx context.Context, project, proposal uuid.UUID) error
	session func(ctx context.Context, u store.User, session uuid.UUID) (context.Context, store.User, bool, error)
	closes  func(ctx context.Context, p store.Project, merger store.User, pr Proposal, asked []issues.Confirmado) ([]issues.Confirmado, error)
	app     func(ctx context.Context, account, grant uuid.UUID, asked []string) (authz.TokenScope, bool, error)
}

// SetAutoMergeQueue dice cómo se encola la evaluación de una petición. Sin cola no se evalúa nada solo.
func (s *Service) SetAutoMergeQueue(f func(ctx context.Context, project, proposal uuid.UUID) error) {
	s.auto.queue = f
}

// SetAutoMergeSession dice cómo se actúa hoy con la sesión con la que se pidió (alcance de SSO incluido); false si ya se cerró.
func (s *Service) SetAutoMergeSession(f func(ctx context.Context, u store.User, session uuid.UUID) (context.Context, store.User, bool, error)) {
	s.auto.session = f
}

// SetAutoMergeCloses dice cuáles de los issues confirmados sigue pidiendo cerrar el texto y puede cerrar quien une. Sin ella no
// se cierra ninguno.
func (s *Service) SetAutoMergeCloses(f func(ctx context.Context, p store.Project, merger store.User, pr Proposal, asked []issues.Confirmado) ([]issues.Confirmado, error)) {
	s.auto.closes = f
}

// SetAutoMergeApp dice a qué llega hoy la autorización de una aplicación conectada (oauthsrv.LiveScope); false si ya no vale. Sin
// ella no se une nada pedido desde una.
func (s *Service) SetAutoMergeApp(f func(ctx context.Context, account, grant uuid.UUID, asked []string) (authz.TokenScope, bool, error)) {
	s.auto.app = f
}

// autoCred es con qué se pidió la unión: un token personal o de agente, la sesión web o la autorización de una aplicación
// conectada (grant, con scope, a qué llegaba entonces; token es ahí su token de acceso, que no está entre los tokens).
type autoCred struct {
	token, session, grant *uuid.UUID
	scope                 []byte
}

func credOf(row store.GetProposalAutoMergeRow) autoCred {
	return autoCred{token: row.TokenID, session: row.SessionID, grant: row.GrantID, scope: row.AppScope}
}

// askedWith es la credencial con la que a está pidiendo. Lo que no sea ni token ni autorización de una aplicación (una credencial
// de CI) queda como un token que no está, y requester lo rechaza.
func (s *Service) askedWith(ctx context.Context, a authz.Actor, session *uuid.UUID) (autoCred, error) {
	c := autoCred{session: session}
	if a.Token == nil {
		return c, nil
	}
	id := a.Token.ID
	c.token = &id
	switch _, err := s.q.GetToken(ctx, id); {
	case err == nil:
		return c, nil
	case !errors.Is(err, pgx.ErrNoRows):
		return c, err
	}
	grant, err := s.q.GetOAuthGrantOfToken(rls.Maintenance(ctx, "unir cuando pase: de qué autorización sale el token"), id) // idioma: no (motivo interno)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	c.grant = &grant
	c.scope, err = json.Marshal(a.Token)
	return c, err
}

// sameReach dice si now alcanza en la organización org lo mismo que then: ni menos ni más.
func sameReach(then, now authz.TokenScope, org uuid.UUID) bool {
	a, capped := then.Ceilings[org]
	b, capsNow := now.Ceilings[org]
	return then.PerProject == nil && now.PerProject == nil &&
		maps.Equal(then.Permissions, now.Permissions) && maps.Equal(then.ProjectIDs, now.ProjectIDs) && maps.Equal(then.OrgIDs, now.OrgIDs) &&
		then.DenyOrgs[org] == now.DenyOrgs[org] &&
		(then.Only == nil) == (now.Only == nil) && maps.Equal(then.Only, now.Only) &&
		capped == capsNow && a.ScopesOnly == b.ScopesOnly && maps.Equal(a.Permissions, b.Permissions) &&
		(a.Projects == nil) == (b.Projects == nil) && maps.Equal(a.Projects, b.Projects)
}

// autoKey marca el contexto de una unión pedida «cuando pase»; lleva la petición.
type autoKey struct{}

func autoRow(ctx context.Context) (store.GetProposalAutoMergeRow, bool) {
	row, ok := ctx.Value(autoKey{}).(store.GetProposalAutoMergeRow)
	return row, ok
}

// errAutoGone: la petición se canceló o se cambió mientras la unión esperaba turno.
var errAutoGone = errors.New("proposals: la unión ya no está pedida") // idioma: no (interno)

// pasajero marca un rechazo que no depende de la propuesta ni de quien une: otro la tiene, o jig está ocupado.
type pasajero struct{ error }

func (e pasajero) Unwrap() error { return e.error }

// transient dice si tiene sentido volver a intentar la unión sola. Lo que jig quizá hizo no se repite.
func transient(err error) bool {
	var busy pasajero
	var mem *tope.MemoryError
	var user *Error
	switch {
	case errors.As(err, &busy):
		return true
	case errors.As(err, &mem):
		return !mem.TooBig
	case errors.Is(err, jigd.ErrUnavailable):
		return !jigd.MaybeDone(err)
	case errors.As(err, &user):
		return user.Retry > 0
	}
	return false
}

// verified dice si la punta subida al tronco corto pasó la verificación.
func verified(det jigd.TrunkInfo, row store.ProposalTrunk) bool {
	return det.Green != nil && *det.Green >= uint64(row.Tip)
}

func titleHash(title string) string { return hashOf([]byte(cleanTitle(title))) }

// AutoMergeOf es la petición viva de pr; nil si no la hay.
func (s *Service) AutoMergeOf(ctx context.Context, pr Proposal) (*AutoMerge, error) {
	row, err := s.q.GetProposalAutoMerge(ctx, pr.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &AutoMerge{Rev: int(row.Rev), By: row.RequestedBy, Handle: row.RequestedHandle, Since: row.CreatedAt.Time}, nil
}

// AutoMergesOf dice cuáles de list están esperando para unirse solas. Solo eso, sin quién lo pidió: para las listas, con una
// consulta. list tiene que ser lo que quien mira ya puede ver.
func (s *Service) AutoMergesOf(ctx context.Context, p store.Project, list []Proposal) (map[uuid.UUID]bool, error) {
	ids := make([]uuid.UUID, 0, len(list))
	for _, pr := range list {
		if pr.State == StateOpen {
			ids = append(ids, pr.ID)
		}
	}
	out := map[uuid.UUID]bool{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.q.ListProposalAutoMergesAmong(ctx, store.ListProposalAutoMergesAmongParams{ProjectID: p.ID, Ids: ids})
	if err != nil {
		return nil, err
	}
	for _, id := range rows {
		out[id] = true
	}
	return out, nil
}

// AutoMergeBlocked dice por qué no se puede dejar pedida la unión de pr; "" si se puede. Solo donde hay verificación previa: su
// tronco corto, con pruebas que corren solas o en cuanto se conecte quien las corre. En español.
func (s *Service) AutoMergeBlocked(ctx context.Context, p store.Project, pr Proposal) string {
	return saidES(s.autoBlocked(ctx, p, pr))
}

// saidES es say en español, que es lo que se guarda y lo que leen la API, MCP y jh; nil es "".
func saidES(say func(context.Context) string) string {
	if say == nil {
		return ""
	}
	return say(idioma.Con(context.Background(), "es"))
}

// autoBlocked es AutoMergeBlocked en el idioma que se pida; nil si se puede.
func (s *Service) autoBlocked(ctx context.Context, p store.Project, pr Proposal) func(context.Context) string {
	switch {
	case pr.State != StateOpen:
		return textos.RevisionAgentesAutoNoAbierta.T
	case pr.Draft:
		return textos.RevisionAgentesAutoBorrador.T
	case pr.PendingApproval != "":
		return textos.RevisionAgentesAutoEsperaZona.T
	case !s.DelegatesAuthor(ctx, p):
		return textos.RevisionAgentesAutoSinPermisoAutoria.T
	}
	if err := s.inOrder(ctx, pr); IsUserError(err) {
		return func(c context.Context) string { return Mensaje(c, err) }
	} else if err != nil {
		return textos.RevisionAgentesAutoNoLeimosAbajo.T
	}
	if err := s.depsMet(ctx, pr); IsUserError(err) {
		return func(c context.Context) string { return Mensaje(c, err) }
	} else if err != nil {
		return textos.RevisionAgentesAutoNoLeimosDepende.T
	}
	if need, err := s.RequiresResolved(ctx, p); err != nil {
		return textos.RevisionAgentesAutoNoLeimosAjustes.T
	} else if need {
		if n, err := s.unresolved(ctx, p, pr.Number); err != nil {
			return textos.RevisionAgentesAutoNoLeimosHilos.T
		} else if n > 0 {
			return func(c context.Context) string {
				return textos.RevisionAgentesAutoResuelvelas.T(c, unresolvedSaid(c, n))
			}
		}
	}
	if c := s.lastCheck(ctx, pr, "aplica"); c != nil && c.State == "fail" {
		return textos.RevisionAgentesAutoChoca.T
	}
	row, have, err := s.trunkRowOf(ctx, pr.ID)
	if err != nil {
		return textos.RevisionAgentesAutoNoLeimosCopia.T
	}
	uploaded := have && !row.ClosedAt.Valid && int(row.Rev) == pr.Rev
	name := ""
	if have && !row.ClosedAt.Valid {
		name = row.Name
	}
	if uploaded {
		det, err := s.trunkDetail(ctx, p.JigdProject, row.Name)
		switch {
		case err != nil:
			return func(c context.Context) string {
				return textos.RevisionAgentesAutoNoLeimosCopiaPor.T(c, jigd.Plain(err))
			}
		case det.HasIncident():
			return textos.RevisionAgentesAutoVerificacionFallo.T
		case verified(det, row):
			return nil
		}
	} else if a := s.lastCheck(ctx, pr, checkSync); a != nil && (a.State == "fail" || a.State == "info" && !s.NeedsRunApproval(ctx, p, pr)) {
		return func(c context.Context) string { return textos.RevisionAgentesAutoSinVerificacion.T(c, a.Detail) }
	}
	switch s.quienPrueba(ctx, p, name) {
	case jigd.PruebasSolas, jigd.PruebasAlConectar:
		return nil
	}
	return textos.RevisionAgentesAutoNoCorrenSolas.T
}

// RequestAutoMerge deja pedida la unión de la versión que merger vio. Comprueba lo mismo que «Unir» (menos la verificación y el
// choque del momento, que se miran al unir) y la encola por si ya está en verde.
func (s *Service) RequestAutoMerge(ctx context.Context, p store.Project, merger store.User, number int, in AutoMergeRequest) (AutoMerge, error) {
	pr, err := s.Get(ctx, p, number)
	if err != nil {
		return AutoMerge{}, err
	}
	if err := s.mergeable(ctx, pr, in.Version); err != nil {
		return AutoMerge{}, err
	}
	cred, err := s.askedWith(ctx, in.Actor, in.Session)
	if err != nil {
		return AutoMerge{}, err
	}
	act, _, lost, err := s.autoRequesterSay(ctx, p, merger.ID, cred)
	if err != nil {
		return AutoMerge{}, err
	}
	if lost != nil {
		return AutoMerge{}, decir(func(c context.Context) string { return textos.RevisionAgentesAutoNoSePuedePedir.T(c, lost(c)) })
	}
	if p.ArchivedAt.Valid {
		return AutoMerge{}, diTexto(textos.RevisionAgentesAutoArchivado)
	}
	if err := s.titleSeen(ctx, p, pr, in.Title); err != nil {
		return AutoMerge{}, err
	}
	if _, err := s.underReview(act, p, merger, pr); err != nil {
		return AutoMerge{}, err
	}
	if say := s.autoBlocked(ctx, p, pr); say != nil {
		return AutoMerge{}, decir(say)
	}
	// Con el cerrojo de versión: ni otra versión ni otro título entran entre la comprobación y la anotación.
	ver := s.versionLock(pr.ID)
	if !ver.LockWithin(2 * time.Second) {
		return AutoMerge{}, diTexto(textos.RevisionAgentesAutoOcupada)
	}
	defer ver.Unlock()
	if pr, err = s.Get(ctx, p, number); err != nil {
		return AutoMerge{}, err
	}
	if err := s.mergeable(ctx, pr, in.Version); err != nil {
		return AutoMerge{}, err
	}
	if err := s.titleSeen(ctx, p, pr, in.Title); err != nil {
		return AutoMerge{}, err
	}
	// Con cambios pedidos no se deja pedida. Los vistos buenos que falten sí se esperan (tryAutoMerge), como el «auto-merge» de GitHub.
	st, err := s.ReviewState(ctx, p, pr)
	if err != nil {
		return AutoMerge{}, err
	}
	if st.vetoed(idioma.Con(ctx, "es"), true) != "" {
		return AutoMerge{}, decir(func(c context.Context) string { return st.vetoed(c, true) })
	}
	if _, err := overridable(ctx, merger, st); err != nil {
		return AutoMerge{}, err
	}
	arg := store.UpsertProposalAutoMergeParams{ProposalID: pr.ID, ProjectID: p.ID, Rev: int32(pr.Rev), TitleHash: titleHash(pr.Title),
		RequestedBy: merger.ID, TokenID: cred.token, SessionID: cred.session, GrantID: cred.grant, AppScope: cred.scope,
		CloseProjects: []uuid.UUID{}, CloseNumbers: []int32{}}
	for _, c := range in.Closes {
		arg.CloseProjects = append(arg.CloseProjects, c.Project)
		arg.CloseNumbers = append(arg.CloseNumbers, int32(c.Number))
	}
	ev := audit.Event{OrgID: &p.OrgID, Action: audit.ProposalAutoMergeOn, ResourceKind: "project", ResourceID: p.Slug, IP: audit.IPFrom(ctx),
		Detail: map[string]any{"proyecto": p.Slug, "propuesta": number, "version": pr.Rev}}.By(in.Actor)
	if err := s.inTx(ctx, func(tx context.Context, q store.Querier) error {
		if err := q.UpsertProposalAutoMerge(tx, arg); err != nil {
			return err
		}
		return audit.Write(tx, q, ev)
	}); err != nil {
		return AutoMerge{}, err
	}
	_ = s.conv.RecordEvent(ctx, Subject(s.cp(ctx, p), number), convActor(merger), "proposal_automerge_on", map[string]any{"version": pr.Rev})
	s.queueAutoMerge(ctx, p.ID, pr.ID)
	return AutoMerge{Rev: pr.Rev, By: merger.ID, Handle: merger.Handle, Since: s.now()}, nil
}

// CancelAutoMerge quita la petición. Pueden quien la pidió, quien puede unir y quien propuso (o responde por su agente).
func (s *Service) CancelAutoMerge(ctx context.Context, p store.Project, account store.User, number int) error {
	pr, err := s.Get(ctx, p, number)
	if err != nil {
		return err
	}
	row, err := s.q.GetProposalAutoMerge(ctx, pr.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return diTexto1(textos.RevisionAgentesAutoNoEspera, number)
	}
	if err != nil {
		return err
	}
	actor, ok := authz.ActorFrom(ctx)
	if !ok || actor.ID != account.ID {
		actor = authz.ActorOf(account)
	}
	may := row.RequestedBy == account.ID || s.ActsForAuthor(ctx, account.ID, pr) ||
		s.access != nil && s.access.Can(ctx, actor, authz.ProjectLand, authz.ProjectRes(p))
	if !may {
		return diTexto(textos.RevisionAgentesAutoSoloCancela)
	}
	// Con el cerrojo de versión: no se cancela por debajo de una unión en marcha.
	ver := s.versionLock(pr.ID)
	if !ver.LockWithin(2 * time.Second) {
		return diTexto(textos.RevisionAgentesAutoOcupada)
	}
	defer ver.Unlock()
	n, err := s.q.DeleteProposalAutoMerge(ctx, pr.ID)
	if err != nil {
		return err
	}
	if n == 0 {
		return diTexto1(textos.RevisionAgentesAutoNoEspera, number)
	}
	audit.New(s.q).Log(ctx, audit.Event{OrgID: &p.OrgID, Action: audit.ProposalAutoMergeOff, ResourceKind: "project", ResourceID: p.Slug,
		IP: audit.IPFrom(ctx), Detail: map[string]any{"proyecto": p.Slug, "propuesta": number, "motivo": "cancelada"}}.By(actor)) // idioma: no (dato de la auditoría)
	_ = s.conv.RecordEvent(ctx, Subject(s.cp(ctx, p), number), convActor(account), "proposal_automerge_off", map[string]any{"reason": "cancelada"}) // idioma: no (dato guardado en la conversación)
	if row.RequestedBy != account.ID {
		asker := s.answersFor(ctx, row.RequestedBy)
		s.tellAutoOff(ctx, p, row, pr.Title, []uuid.UUID{asker}, &account.ID, "@"+account.Handle,
			fmt.Sprintf("@%s canceló la unión automática de #%d", account.Handle, number), "unir-cancelada") // idioma: no (se guarda con la petición)
		// A quien propuso, sin decir quién: en la conversación ese nombre es de los miembros.
		if to, ok := s.autoProposer(ctx, p, row, &account.ID); ok && to != asker {
			s.tellAutoOff(ctx, p, row, pr.Title, []uuid.UUID{to}, &account.ID, systemActor.Name,
				fmt.Sprintf("Se canceló la unión automática de #%d", number), "unir-cancelada-propuesta") // idioma: no (se guarda con la petición)
		}
	}
	return nil
}

// dropAuto quita una petición que ya no puede cumplirse y se lo dice a quien la pidió y a quien propuso. by es la cuenta cuyo
// cambio la dejó sin efecto (nil: nadie con cuenta): a quien propuso no se le cuenta lo que hizo ella misma. Si entretanto se
// quitó o se volvió a pedir, no hace nada.
func (s *Service) dropAuto(ctx context.Context, p store.Project, row store.GetProposalAutoMergeRow, why string, by *uuid.UUID) {
	number := int(row.Number)
	n, err := s.q.DeleteProposalAutoMergeAt(ctx, store.DeleteProposalAutoMergeAtParams{ProposalID: row.ProposalID, CreatedAt: row.CreatedAt})
	if err != nil {
		slog.Error("propuestas: no se pudo quitar la unión pedida", "proyecto", p.Slug, "propuesta", number, "error", err)
		return
	}
	if n == 0 {
		return
	}
	audit.New(s.q).Log(ctx, audit.Event{OrgID: &p.OrgID, ActorKind: "system", OnBehalfOf: &row.RequestedBy, Action: audit.ProposalAutoMergeOff,
		ResourceKind: "project", ResourceID: p.Slug, Detail: map[string]any{"proyecto": p.Slug, "propuesta": number, "motivo": why}})
	_ = s.conv.RecordEvent(ctx, Subject(s.cp(ctx, p), number), systemActor, "proposal_automerge_off", map[string]any{"reason": why})
	title := ""
	if pr, err := s.Get(ctx, p, number); err == nil {
		title = pr.Title
	}
	// El motivo lo pueden leer los dos: en la conversación lo ven los miembros y quien propuso (conv.redactApproval).
	targets := []uuid.UUID{s.answersFor(ctx, row.RequestedBy)}
	if to, ok := s.autoProposer(ctx, p, row, by); ok && to != targets[0] {
		targets = append(targets, to)
	}
	s.tellAutoOff(ctx, p, row, title, targets, nil, systemActor.Name, fmt.Sprintf("#%d no se unió sola: %s", number, why), "unir-desactivada") // idioma: no (se guarda con la petición)
	s.changed(p, number)
}

// autoOff es dropAuto para quien solo sabe qué le pasó a la propuesta (versión nueva, borrador, cierre) y quién lo hizo.
func (s *Service) autoOff(ctx context.Context, p store.Project, proposal uuid.UUID, why string, by *uuid.UUID) {
	row, err := s.q.GetProposalAutoMerge(ctx, proposal)
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			slog.Error("propuestas: no se pudo leer la unión pedida", "proyecto", p.Slug, "error", err)
		}
		return
	}
	s.dropAuto(ctx, p, row, why, by)
}

// forgetAuto quita la petición sin avisar: la propuesta ya se unió, o se reabre y lo pedido era de antes.
func (s *Service) forgetAuto(ctx context.Context, proposal uuid.UUID) {
	if _, err := s.q.DeleteProposalAutoMerge(ctx, proposal); err != nil {
		slog.Error("propuestas: no se pudo quitar la unión pedida", "error", err)
	}
}

// answersFor es a quién se le avisa en nombre de account: si es un agente, la persona que responde por él.
func (s *Service) answersFor(ctx context.Context, account uuid.UUID) uuid.UUID {
	if u, err := s.q.GetUser(ctx, account); err == nil && u.Kind == "agent" && u.ResponsibleUserID != nil {
		return *u.ResponsibleUserID
	}
	return account
}

// autoProposer es a quién avisar por haber propuesto; false si no hay nadie o si lo que dejó la unión sin efecto lo hizo esa
// misma cuenta (by) o su agente.
func (s *Service) autoProposer(ctx context.Context, p store.Project, row store.GetProposalAutoMergeRow, by *uuid.UUID) (uuid.UUID, bool) {
	pr, err := s.q.GetProposal(ctx, store.GetProposalParams{ProjectID: p.ID, Number: row.Number})
	if err != nil {
		return uuid.UUID{}, false
	}
	to, ok := recipientOf(pr)
	if !ok || by != nil && (*by == to || pr.AuthorID != nil && *by == *pr.AuthorID) {
		return uuid.UUID{}, false
	}
	return to, true
}

// tellRequester avisa a quien pidió la unión.
func (s *Service) tellRequester(ctx context.Context, p store.Project, row store.GetProposalAutoMergeRow, title string, by *uuid.UUID, who, what, kind string) {
	s.tellAutoOff(ctx, p, row, title, []uuid.UUID{s.answersFor(ctx, row.RequestedBy)}, by, who, what, kind)
}

// tellAutoOff deja en «Avisos» de targets lo que pasó con una unión pedida. Quien ya no puede leer el proyecto no lo recibe
// (notify).
func (s *Service) tellAutoOff(ctx context.Context, p store.Project, row store.GetProposalAutoMergeRow, title string, targets []uuid.UUID, by *uuid.UUID, who, what, kind string) {
	if s.hub == nil {
		return
	}
	if title != "" {
		what += " (" + title + ")"
	}
	s.publish(ctx, by, notify.Event{
		Project: p, Kind: notify.KindProposal, Targets: targets, Actor: who, Subject: subjectOf(row.Number), Title: what,
		Href: s.Href(ctx, p, int(row.Number)), Key: fmt.Sprintf("propuesta:%s:%d:%s:%d", p.ID, row.Number, kind, row.CreatedAt.Time.UnixNano()),
		Data: map[string]any{"number": row.Number}, Mail: notify.CatReview,
	})
}

// autoRequester comprueba que account pueda hoy dejar unir, como si pulsara ahora, y devuelve el contexto con el que actúa.
// lost dice por qué ya no; err es que no se pudo comprobar. c es con qué se pidió. Desde una aplicación conectada, además, su
// autorización tiene que seguir viva y llegar hoy a lo mismo que entonces; si no se puede saber, no.
func (s *Service) autoRequester(ctx context.Context, p store.Project, account uuid.UUID, c autoCred) (context.Context, store.User, string, error) {
	act, u, lost, err := s.autoRequesterSay(ctx, p, account, c)
	return act, u, saidES(lost), err
}

// autoRequesterSay es autoRequester con lost en el idioma que se pida; nil si puede.
func (s *Service) autoRequesterSay(ctx context.Context, p store.Project, account uuid.UUID, c autoCred) (context.Context, store.User, func(context.Context) string, error) {
	if c.grant == nil && c.scope == nil {
		return s.requesterSay(ctx, p, account, c.token, c.session, nil)
	}
	var none store.User
	if c.grant == nil || c.scope == nil || s.auto.app == nil {
		return ctx, none, textos.RevisionAgentesAutoSinComprobarApp.T, nil
	}
	var then authz.TokenScope
	if err := json.Unmarshal(c.scope, &then); err != nil {
		return ctx, none, nil, err
	}
	asked := make([]string, 0, len(then.Permissions))
	for perm := range then.Permissions {
		asked = append(asked, string(perm))
	}
	slices.Sort(asked)
	now, live, err := s.auto.app(ctx, account, *c.grant, asked)
	switch {
	case err != nil:
		return ctx, none, nil, err
	case !live:
		return ctx, none, textos.RevisionAgentesAutoAppSinAcceso.T, nil
	case !sameReach(then, now, p.OrgID):
		return ctx, none, textos.RevisionAgentesAutoAppOtroAlcance.T, nil
	}
	return s.requesterSay(ctx, p, account, nil, c.session, &now)
}

// requester es autoRequester para un token o una sesión; app, sin token, es el alcance de la credencial de una aplicación
// conectada o de CI, ya comprobada por quien llama.
func (s *Service) requester(ctx context.Context, p store.Project, account uuid.UUID, tokenID, sessionID *uuid.UUID, app *authz.TokenScope) (context.Context, store.User, string, error) {
	act, u, lost, err := s.requesterSay(ctx, p, account, tokenID, sessionID, app)
	return act, u, saidES(lost), err
}

// requesterSay es requester con lost en el idioma que se pida; nil si puede.
func (s *Service) requesterSay(ctx context.Context, p store.Project, account uuid.UUID, tokenID, sessionID *uuid.UUID, app *authz.TokenScope) (context.Context, store.User, func(context.Context) string, error) {
	u, err := s.q.GetUser(ctx, account)
	if errors.Is(err, pgx.ErrNoRows) {
		return ctx, u, textos.RevisionAgentesAutoSinCuenta.T, nil
	}
	if err != nil {
		return ctx, u, nil, err
	}
	if u.DisabledAt.Valid {
		return ctx, u, textos.RevisionAgentesAutoCuentaDesactivada.T, nil
	}
	if sessionID != nil && s.auto.session != nil {
		in, seen, alive, err := s.auto.session(ctx, u, *sessionID)
		if err != nil {
			return ctx, u, nil, err
		}
		if alive {
			ctx, u = in, seen
		} else {
			org, err := s.q.GetOrg(ctx, p.OrgID)
			if err != nil {
				return ctx, u, nil, err
			}
			if org.RequireSso {
				return ctx, u, textos.RevisionAgentesAutoSesionSSO.T, nil
			}
			if org.SessionMaxHours > 0 {
				return ctx, u, textos.RevisionAgentesAutoSesionLimite.T, nil
			}
		}
	}
	actor := authz.ActorOf(u)
	if tokenID != nil {
		tok, err := s.q.GetToken(ctx, *tokenID)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return ctx, u, textos.RevisionAgentesAutoCredencialCI.T, nil
		case err != nil:
			return ctx, u, nil, err
		case tok.UserID != u.ID || tok.RevokedAt.Valid:
			return ctx, u, textos.RevisionAgentesAutoTokenRevocado.T, nil
		case tok.ExpiresAt.Valid && !tok.ExpiresAt.Time.After(s.now()):
			return ctx, u, textos.RevisionAgentesAutoTokenVencido.T, nil
		}
		actor = actor.WithToken(tokens.ScopeOf(tok))
	} else if app != nil {
		actor = actor.WithToken(*app)
	}
	ctx = authz.WithActor(ctx, func() authz.Actor { return actor })
	if s.community != nil {
		blocked, err := s.community.BlockedInProject(ctx, p.ID, u)
		if err != nil {
			return ctx, u, nil, err
		}
		if blocked {
			return ctx, u, textos.RevisionAgentesAutoCuentaBloqueada.T, nil
		}
		if err := s.community.CheckOrgBlock(ctx, p, u); community.IsUser(err) {
			return ctx, u, func(c context.Context) string { return idioma.Mensaje(c, err) }, nil
		} else if err != nil {
			return ctx, u, nil, err
		}
	}
	if s.access != nil {
		d, err := s.access.Decide(ctx, actor, authz.ProjectLand, authz.ProjectRes(p))
		if err != nil {
			return ctx, u, nil, err
		}
		if !d.Allowed {
			return ctx, u, func(c context.Context) string {
				why := textos.RevisionAgentesAutoYaNoUne.T(c, u.Handle)
				if d.Reason != "" {
					why += " (" + d.Reason + ")"
				}
				return why
			}, nil
		}
	}
	return ctx, u, nil, nil
}

// autoReady dice si la versión de pr ya está en verde (green) o ya no lo va a estar (why).
func (s *Service) autoReady(ctx context.Context, p store.Project, pr Proposal) (green bool, why string, err error) {
	if c := s.lastCheck(ctx, pr, "aplica"); c != nil && c.State == "fail" {
		return false, "choca con cambios que ya están en el tronco: hay que ponerla al día", nil // idioma: no (se guarda con la petición)
	}
	row, have, err := s.trunkRowOf(ctx, pr.ID)
	if err != nil {
		return false, "", err
	}
	if !have || row.ClosedAt.Valid || int(row.Rev) != pr.Rev { // la versión todavía no está en su tronco
		a := s.lastCheck(ctx, pr, checkSync)
		if a != nil && (a.State == "fail" || a.State == "info" && !s.NeedsRunApproval(ctx, p, pr)) {
			return false, "esta versión no tiene verificación previa. " + a.Detail, nil // idioma: no (se guarda con la petición)
		}
		return false, "", nil
	}
	det, err := s.trunkDetail(ctx, p.JigdProject, row.Name)
	switch {
	case jigd.IsNotFound(err):
		return false, "", nil
	case err != nil:
		return false, "", err
	case det.IsClosed():
		return false, "", nil
	case det.HasIncident():
		return false, "la verificación previa falló", nil // idioma: no (se guarda con la petición)
	}
	return verified(det, row), "", nil
}

// stillAuto, ya con los cerrojos de la unión puestos, repite lo que la unión sola añade a «Unir»: la petición sigue viva, quien
// la pidió sigue pudiendo y la versión sigue en verde. Sin petición en el contexto no hace nada.
func (s *Service) stillAuto(ctx context.Context, p store.Project, pr Proposal) error {
	want, ok := autoRow(ctx)
	if !ok {
		return nil
	}
	row, err := s.q.GetProposalAutoMerge(ctx, pr.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return errAutoGone
	}
	if err != nil {
		return err
	}
	if !row.CreatedAt.Time.Equal(want.CreatedAt.Time) {
		return errAutoGone
	}
	_, _, lost, err := s.autoRequester(ctx, p, row.RequestedBy, credOf(row))
	if err != nil {
		return err
	}
	if lost != "" {
		return fail("%s", lost)
	}
	green, why, err := s.autoReady(ctx, p, pr)
	switch {
	case err != nil:
		return err
	case why != "":
		return fail("%s", why)
	case !green:
		return pasajero{fail("La verificación previa todavía no está en verde.")} // idioma: no (se guarda con la petición)
	}
	return nil
}

// RunAutoMerge evalúa una petición: la une si ya toca, la quita si ya no puede cumplirse y si no la deja. Es idempotente. El
// error es pasajero y la cola lo reintenta; en el último intento (last) la petición se quita.
func (s *Service) RunAutoMerge(ctx context.Context, p store.Project, base string, proposal uuid.UUID, last bool) error {
	row, err := s.q.GetProposalAutoMerge(ctx, proposal)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if row.ProjectID != p.ID {
		return nil
	}
	why, err := s.tryAutoMerge(ctx, p, base, row)
	if err != nil {
		if !last {
			return err
		}
		slog.Error("propuestas: la unión pedida se abandona", "proyecto", p.Slug, "propuesta", row.Number, "error", err)
		why = "no se pudo comprobar o unir después de varios intentos" // idioma: no (se guarda con la petición)
	}
	if why != "" {
		s.dropAuto(ctx, p, row, why, nil)
	}
	return nil
}

func (s *Service) tryAutoMerge(ctx context.Context, p store.Project, base string, row store.GetProposalAutoMergeRow) (string, error) {
	pr, err := s.Get(ctx, p, int(row.Number))
	if errors.Is(err, ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	switch {
	case pr.State == StateMerged:
		s.forgetAuto(ctx, pr.ID)
		return "", nil
	case pr.State != StateOpen:
		return "se cerró", nil // idioma: no (se guarda con la petición)
	case pr.Rev != int(row.Rev):
		return fmt.Sprintf("hay una versión nueva, la %d", pr.Rev), nil // idioma: no (se guarda con la petición)
	case pr.Draft:
		return "pasó a borrador", nil // idioma: no (se guarda con la petición)
	case pr.PendingApproval != "":
		return "ya está en jig esperando la aprobación de una zona protegida: entrará al aprobarse", nil // idioma: no (se guarda con la petición)
	case p.ArchivedAt.Valid:
		return "el proyecto está archivado", nil // idioma: no (se guarda con la petición)
	}
	act, u, lost, err := s.autoRequester(ctx, p, row.RequestedBy, credOf(row))
	if err != nil || lost != "" {
		return lost, err
	}
	if titleHash(pr.Title) != row.TitleHash {
		return "el título cambió desde que se pidió", nil // idioma: no (se guarda con la petición)
	}
	green, why, err := s.autoReady(act, p, pr)
	if err != nil || why != "" || !green {
		return why, err
	}
	review, err := s.ReviewState(act, p, pr)
	if err != nil {
		return "", err
	}
	if review.AwaitsApproval() { // en verde, pero aún sin los vistos buenos: la petición se queda
		return "", nil
	}
	if held, err := s.analysisHeld(act, p, pr); err != nil || held != "" { // un umbral que bloquea: se espera igual
		return "", err
	}
	var closes []issues.Confirmado
	if s.auto.closes != nil && len(row.CloseNumbers) > 0 {
		asked := make([]issues.Confirmado, 0, len(row.CloseNumbers))
		for i, n := range row.CloseNumbers {
			asked = append(asked, issues.Confirmado{Project: row.CloseProjects[i], Number: int(n)})
		}
		if closes, err = s.auto.closes(act, p, u, pr, asked); err != nil {
			return "", err
		}
	}
	res, err := s.MergeSeen(context.WithValue(act, autoKey{}, row), p, base, u, pr.Number, pr.Rev, pr.Title, closes...)
	var moved *ErrVersionChanged
	var need *ErrNeedsUpdate
	switch {
	case errors.Is(err, errAutoGone):
		return "", nil
	case res.Tx != 0: // entró, aunque jighub no haya podido anotarlo: no se repite
		s.forgetAuto(ctx, pr.ID)
		s.tellRequester(ctx, p, row, pr.Title, nil, systemActor.Name, fmt.Sprintf("#%d se unió sola como @%d", pr.Number, res.Tx), "unida-sola") // idioma: no (se guarda con la petición)
		s.changed(p, pr.Number)
		return "", nil
	case res.Pending:
		return "una zona protegida retuvo la unión: entrará cuando se apruebe", nil // idioma: no (se guarda con la petición)
	case err == nil:
		return "", nil
	case errors.Is(err, ErrNotFound):
		return "", nil
	case errors.Is(err, ErrTitleChanged):
		return "el título cambió desde que se pidió", nil // idioma: no (se guarda con la petición)
	case errors.As(err, &moved):
		return "hay una versión nueva", nil // idioma: no (se guarda con la petición)
	case errors.As(err, &need):
		return "choca con cambios que ya están en el tronco: hay que ponerla al día", nil // idioma: no (se guarda con la petición)
	case errors.As(err, new(*jigd.ClosedGate)): // congelado o fuera de horario: sigue pedida y entra cuando se abra
		return "", nil
	case transient(err):
		return "", err
	case jigd.MaybeDone(err):
		return "jig no contestó y no se sabe si llegó a entrar: míralo en el tronco antes de unirla", nil // idioma: no (se guarda con la petición)
	case IsUserError(err):
		return err.Error(), nil
	}
	return "", err
}

// queueAutoMerge encola la evaluación. Si la cola falla no se pierde: el vigilante vuelve a preguntar (KickAutoMerges).
func (s *Service) queueAutoMerge(ctx context.Context, project, proposal uuid.UUID) {
	if s.auto.queue == nil {
		return
	}
	if err := s.auto.queue(ctx, project, proposal); err != nil {
		slog.Warn("propuestas: no se pudo encolar la unión pedida", "error", err)
	}
}

// kickAutoMerge encola la de una propuesta a cuyo tronco se acaba de intentar subir la versión, si alguien la pidió.
func (s *Service) kickAutoMerge(ctx context.Context, p store.Project, number int) {
	if s.auto.queue == nil {
		return
	}
	pr, err := s.Get(ctx, p, number)
	if err != nil {
		return
	}
	if _, err := s.q.GetProposalAutoMerge(ctx, pr.ID); err == nil {
		s.queueAutoMerge(ctx, p.ID, pr.ID)
	}
}

// KickAutoMerges encola las peticiones de p que ya tienen algo decidido. Lo llama el vigilante en cada pasada: una consulta.
func (s *Service) KickAutoMerges(ctx context.Context, p store.Project) error {
	if s.auto.queue == nil {
		return nil
	}
	ids, err := s.q.ListDueProposalAutoMerges(ctx, p.ID)
	if err != nil {
		return err
	}
	for _, id := range ids {
		s.queueAutoMerge(ctx, p.ID, id)
	}
	return nil
}
