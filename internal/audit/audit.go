// Package audit escribe el registro de auditoría de accesos de jighub: entradas, tokens y cambios de permisos.
//
// La tabla `audit_events` es de solo escritura (triggers por sentencia que prohíben UPDATE, DELETE y TRUNCATE, en la padre
// y en cada partición) y está particionada por mes. Los cambios de permisos se registran en la misma transacción que el cambio (LogTx): si no se puede auditar, no se
// hace. Las entradas y los accesos denegados se registran sin bloquear (Log): un fallo se anota en el registro del servidor.
// Lo que se escribe fuera de una transacción (Log, Record) se suelta de la cancelación de la petición: lo que ya pasó consta
// aunque quien lo pidió corte la conexión.
package audit

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// Acciones registradas. Los nombres son estables: los consumen la API y los webhooks.
const (
	LoginPasskey   = "auth.login.passkey"
	LoginRecovery  = "auth.login.recovery"
	LoginFailed    = "auth.login.failed"
	LoginNewDevice = "auth.login.new_device"
	Logout         = "auth.logout"
	SessionRevoked = "auth.session.revoked"
	OthersRevoked  = "auth.session.revoked_others"
	// ImportLeftoverForgotten: quien administra cerró a mano lo que una importación dejó apuntado en jig.
	ImportLeftoverForgotten = "instance.import.forgotten"

	NoticeSet         = "instance.notice.set"
	NoticeCleared     = "instance.notice.cleared"
	MaintenanceOn     = "instance.maintenance.on"
	MaintenanceOff    = "instance.maintenance.off"
	AccessClosed      = "auth.access.closed" // sesiones y tokens cortados desde el servidor tras un incidente
	SignUp            = "auth.signup"
	PasskeyAdded      = "auth.passkey.added"
	PasskeyRemoved    = "auth.passkey.removed"
	IdentityLinked    = "auth.identity.linked"
	IdentityUnlinked  = "auth.identity.unlinked"
	TokenCreated      = "token.created"
	TokenRevoked      = "token.revoked"
	TokenRotated      = "token.rotated"
	TokenExchanged    = "token.exchanged"
	TokenRejected     = "token.rejected"
	SigningKeyRotated = "signing_key.rotated"
	OrgCreated        = "org.created"
	MemberAdded       = "org.member.added"
	MemberRole        = "org.member.role"
	MemberRemoved     = "org.member.removed"
	OutsideRemoved    = "org.outside.removed" // se le quitó todo a un colaborador externo
	OutsideExported   = "org.outside.exported"
	AccessCut         = "account.access.cut" // lo que una cuenta perdió al salir de una organización; es suyo, sin organización
	InvitationCreated = "org.invitation.created"
	InvitationUsed    = "org.invitation.used"
	InvitationClaimed = "org.invitation.claimed" // se creó una cuenta con el enlace; todavía no aceptó
	InvitationRevoked = "org.invitation.revoked"
	InvitationRefused = "org.invitation.rejected"
	TeamCreated       = "team.created"
	TeamDeleted       = "team.deleted"
	TeamMemberAdded   = "team.member.added"
	TeamMemberRemoved = "team.member.removed"
	TeamParentSet     = "team.parent.set"
	TeamProviderAllow = "team.provider.allow"
	TeamUpdated       = "team.updated" // nombre, descripción o reparto de revisiones
	// TeamJoined va en el registro de seguridad de quien entra en un equipo, con quién lo aprobó; es suyo, sin organización.
	TeamJoined = "account.team.joined"
	// Pedir entrar a un equipo; aceptar es un team.member.added con «por_peticion».
	TeamJoinRequested     = "team.join.requested"
	TeamJoinCancelled     = "team.join.cancelled"
	TeamJoinRejected      = "team.join.rejected"
	TeamMaintainerAdded   = "team.maintainer.added"
	TeamMaintainerRemoved = "team.maintainer.removed"
	ProjectCreated        = "project.created"
	ProposalMerged        = "proposal.merged"
	ProjectRoleSet        = "project.role.set"
	ProjectRoleGone       = "project.role.removed"
	// Poner o quitar la fecha de un acceso, y retirar el que venció (accounts/accesos_caducidad.go).
	ProjectRoleExpiry  = "project.role.expiry"
	ProjectRoleExpired = "project.role.expired"
	ProjectVisibility  = "project.visibility"
	VisibilitySynced   = "project.visibility.sync"
	// El interruptor «clonar sin cuenta» de la instalación (accounts/lecturas.go).
	PublicReads = "instance.public_reads"
	// El proyecto de jig se volvió a crear por fuera (accounts/identidad.go).
	ProjectJigDoubt    = "project.jig.doubt"
	ProjectJigRelinked = "project.jig.relinked"
	ProjectJigUnlinked = "project.jig.unlinked"
	ProjectJigReplaced = "project.jig.replaced" // la administración puso otro proyecto de jig (internal/cambiomotor)
	ProjectUpdated     = "project.updated"
	// Alguien pidió al restaurar un respaldo que un proyecto borrado no se volviera a borrar (web/purgados.go).
	ProjectRestoreKept   = "project.restore.kept"
	ProjectRestoreClosed = "project.restore.closed"
	// Quien administra volvió a eliminar lo que un respaldo había traído de vuelta (web/cuarentena.go).
	RestorePurgeApplied = "instance.restore.purged"
	// Encender o apagar secciones del proyecto (issues, wiki, discusiones).
	ProjectSections = "project.sections"
	// Descartar y reabrir un aviso de una dependencia (internal/deps).
	DependencyDismissed = "project.dependency.dismissed"
	DependencyReopened  = "project.dependency.reopened"
	// Descartar y reabrir un resultado de análisis y borrar un informe (internal/analysis).
	AnalysisDismissed      = "project.analysis.dismissed"
	AnalysisReopened       = "project.analysis.reopened"
	AnalysisReportDeleted  = "project.analysis.report.deleted"
	AnalysisReportRestored = "project.analysis.report.restored"
	// Cambiar los umbrales y el aviso de los informes de análisis.
	AnalysisSettings = "project.analysis.settings"
	// Un envío que deja fuera resultados abiertos (un informe vacío, por ejemplo): queda quién lo mandó.
	AnalysisResultsGone = "project.analysis.results.gone"
	AgentCreated        = "agent.created"
	AgentUpdated        = "agent.updated"
	AgentDisabled       = "agent.disabled"
	AccessDenied        = "access.denied"
	WebhookCreated      = "webhook.created"
	WebhookUpdated      = "webhook.updated"
	WebhookDeleted      = "webhook.deleted"
	WebhookSecret       = "webhook.secret.rotated"

	// Automatizaciones de issues (internal/automations). Disabled es la que jighub apaga sola.
	AutomationCreated  = "automation.created"
	AutomationPaused   = "automation.paused"
	AutomationEnabled  = "automation.enabled"
	AutomationDeleted  = "automation.deleted"
	AutomationDisabled = "automation.disabled"
	AutomationUpdated  = "automation.updated"

	// LoginEmailRecovery es recuperar el acceso con un código por correo y una passkey nueva.
	LoginEmailRecovery = "auth.recovery.email"
)

// Resultado de una acción.
const (
	OK     = "ok"
	Denied = "denied"
	Failed = "error"
)

// Event es una línea de auditoría. Detail lleva datos propios de la acción (nunca secretos ni tokens).
type Event struct {
	OrgID        *uuid.UUID
	ActorID      uuid.UUID // uuid.Nil: nadie (por ejemplo, un intento de entrada fallido)
	ActorKind    string
	OnBehalfOf   *uuid.UUID
	Action       string
	ResourceKind string
	ResourceID   string
	Result       string
	IP           string
	TokenID      *uuid.UUID
	Detail       map[string]any
}

// By rellena el actor de un evento a partir del actor de autorización.
func (e Event) By(a authz.Actor) Event {
	e.ActorID, e.ActorKind = a.ID, a.Kind
	if e.ActorKind == "" {
		e.ActorKind = "person"
	}
	if a.Token != nil {
		e.TokenID = Credential(a)
		if e.OnBehalfOf == nil {
			e.OnBehalfOf = a.Token.Responsible
		}
	}
	return e
}

// Credential es con qué se hizo algo, para TokenID: el token de la API, o la autorización de una aplicación, jh o jig (su
// token de acceso se renueva y después no se podría saber de quién era). nil sin token.
func Credential(a authz.Actor) *uuid.UUID {
	if a.Token == nil {
		return nil
	}
	id := a.Token.ID
	if a.Token.Grant != uuid.Nil {
		id = a.Token.Grant
	}
	return &id
}

// Recorder escribe eventos.
type Recorder struct {
	q store.Querier
}

// New crea el escritor.
func New(q store.Querier) *Recorder { return &Recorder{q: q} }

// Log escribe sin interrumpir: si falla, lo anota. Para entradas, denegaciones y lo que ya pasó fuera de una transacción.
func (r *Recorder) Log(ctx context.Context, e Event) {
	if err := Record(ctx, r.q, e); err != nil {
		slog.Error("auditoría: no se pudo registrar", "acción", e.Action, "error", err)
	}
}

// writeWait es lo más que se espera a una escritura de auditoría suelta de la petición.
const writeWait = 10 * time.Second

// Detach suelta ctx de la cancelación de la petición, con plazo propio. Conserva sus valores, entre ellos la organización con
// la que RLS deja escribir la línea.
func Detach(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), writeWait)
}

// Record es Write para lo que ya pasó, fuera de una transacción: la línea no se pierde porque se corte la petición. Dentro de
// una transacción se usa Write, que tiene que fallar con ella.
// Los rechazos se agrupan (agrupado.go).
func Record(ctx context.Context, q store.Querier, e Event) error {
	grouped := e.Result == Denied && !cadaUno[e.Action]
	if grouped {
		rejections.start()
		write, closed := rejections.admit(ctx, q, e, time.Now())
		closed.write()
		if !write {
			return nil
		}
	}
	ctx, cancel := Detach(ctx)
	defer cancel()
	err := Write(ctx, q, e)
	if err != nil && grouped {
		rejections.forget(q, e)
	}
	return err
}

// Write escribe un evento con las consultas dadas (por ejemplo las de una transacción, para que el cambio y su
// registro entren o fallen juntos).
func Write(ctx context.Context, q store.Querier, e Event) error {
	if e.Result == "" {
		e.Result = OK
	}
	if e.ActorKind == "" {
		e.ActorKind = "person"
	}
	e.ResourceID = clip(e.ResourceID)
	detail := []byte(`{}`)
	if len(e.Detail) > 0 {
		b, err := json.Marshal(clipValue(e.Detail))
		if err != nil {
			return err
		}
		detail = b
	}
	var actor *uuid.UUID
	if e.ActorID != uuid.Nil {
		id := e.ActorID
		actor = &id
	}
	return q.InsertAudit(ctx, store.InsertAuditParams{
		OrgID: e.OrgID, ActorID: actor, ActorKind: e.ActorKind, OnBehalfOf: e.OnBehalfOf, Action: e.Action,
		ResourceKind: e.ResourceKind, ResourceID: e.ResourceID, Result: e.Result, Ip: e.IP, TokenID: e.TokenID, Detail: detail,
	})
}

// maxText es lo más que mide el recurso, o un texto del detalle, de una línea: parte de ellos la escribe quien hace la
// petición (una ruta, un nombre de cliente) y la auditoría no se borra.
const maxText = 512

// clip recorta s a maxText bytes sin partir un carácter.
func clip(s string) string {
	if len(s) <= maxText {
		return s
	}
	n := maxText - len("…")
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}

// clipValue recorta los textos que lleve v, en copias: el detalle de quien llama no cambia.
func clipValue(v any) any {
	switch x := v.(type) {
	case string:
		return clip(x)
	case []string:
		out := make([]string, len(x))
		for i, s := range x {
			out[i] = clip(s)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, s := range x {
			out[i] = clipValue(s)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, s := range x {
			out[k] = clipValue(s)
		}
		return out
	}
	return v
}

// Item es uno de los recursos de un hecho que se repite sobre muchos (WriteEach).
type Item struct {
	ResourceID string
	Detail     map[string]any
}

// WriteEach anota e una vez por recurso, con su identificador y su detalle, en una sola sentencia.
func WriteEach(ctx context.Context, q store.Querier, e Event, items []Item) error {
	if len(items) == 0 {
		return nil
	}
	if e.Result == "" {
		e.Result = OK
	}
	if e.ActorKind == "" {
		e.ActorKind = "person"
	}
	ids, details := make([]string, len(items)), make([]string, len(items))
	for i, it := range items {
		b, err := json.Marshal(clipValue(it.Detail))
		if err != nil {
			return err
		}
		ids[i], details[i] = clip(it.ResourceID), string(b)
	}
	var actor *uuid.UUID
	if e.ActorID != uuid.Nil {
		actor = &e.ActorID
	}
	return q.InsertAuditEach(ctx, store.InsertAuditEachParams{
		OrgID: e.OrgID, ActorID: actor, ActorKind: e.ActorKind, OnBehalfOf: e.OnBehalfOf, Action: e.Action,
		ResourceKind: e.ResourceKind, ResourceIds: ids, Result: e.Result, Ip: e.IP, TokenID: e.TokenID, Details: details,
	})
}

// EnsurePartitions crea las particiones del mes actual y de los dos siguientes si faltan.
func EnsurePartitions(ctx context.Context, q store.Querier, now time.Time) error {
	first := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < 3; i++ {
		d := first.AddDate(0, i, 0)
		if err := q.EnsureAuditPartition(ctx, pgtype.Date{Time: d, Valid: true}); err != nil {
			return err
		}
	}
	return nil
}
