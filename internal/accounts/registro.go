package accounts

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Registro de seguridad de la cuenta: lo que cada persona ve de su propia cuenta (docs/diseno/registro-de-seguridad.md). Sale
// de la auditoría. Solo entran las acciones de esta lista: una acción nueva sobre una cuenta se apunta aquí.

// SecurityLogKind es un grupo de acciones por el que se puede filtrar.
type SecurityLogKind struct {
	Key     string
	Label   idioma.Texto
	prefix  string
	actions []string
}

var securityLogKinds = []SecurityLogKind{
	{Key: "entradas", Label: textos.OrgFLogSignIns, prefix: "auth.login.", actions: []string{
		audit.Logout, audit.SignUp, audit.SessionRevoked, audit.OthersRevoked, audit.Confirmed, audit.ConfirmFailed, audit.SSOLogin,
		audit.LoginEmailRecovery, audit.RecoveryLinkCreated, audit.RecoveryCodeUsed, audit.TOTPFailed, audit.TOTPLocked,
		audit.TOTPLockedQuiet, audit.SecondFactorRequired, audit.SecondFactorPassed, audit.AccessClosed,
		audit.AccountLoginFailed,
	}},
	{Key: "acceso", Label: textos.OrgFLogAccess, actions: []string{
		audit.PasskeyAdded, audit.PasskeyRemoved, audit.TOTPEnabled, audit.TOTPDisabled, audit.RecoveryCodesRegenerated,
		audit.IdentityLinked, audit.IdentityUnlinked, audit.SSOLinked, audit.AccountEmailChangeRequested, audit.AccountEmailChanged,
		audit.AccountEmailChangeCancelled,
	}},
	{Key: "tokens", Label: textos.OrgFLogTokens, actions: []string{
		audit.TokenCreated, audit.TokenRevoked, audit.TokenRotated, audit.SSOTokenAuthorized, audit.SSOTokenWithdrawn,
		audit.SSOTokenAnnulled, audit.SSOTokenRequired, audit.CredentialRevokedByHolder,
		audit.CredentialExposed, audit.CredentialRevokedExposed,
	}},
	{Key: "aplicaciones", Label: textos.OrgFLogApps, actions: []string{
		audit.OAuthGrantCreated, audit.OAuthGrantDenied, audit.OAuthGrantRevoked, audit.OAuthTokenRevoked, audit.OAuthTokenReuse,
		audit.DeviceApproved, audit.DeviceDenied, audit.DeviceRevoked, audit.DeviceReuse, audit.RunnerRegistered, audit.RunnerRevoked,
	}},
	{Key: "organizaciones", Label: textos.ComunOrganizaciones, actions: []string{
		audit.OrgCreated, audit.MemberAdded, audit.MemberRole, audit.MemberRemoved, audit.AccessCut, audit.InvitationUsed,
		audit.InvitationClaimed, audit.InvitationRefused, audit.SSOJIT, audit.TeamJoined, audit.TeamLeft, audit.OrgRemoved, "moderation.org.design.blank", "moderation.org.page.blank", audit.OrgWebhookNotice, audit.OrgWebhookReview, audit.ScimMarkLifted, audit.ScimMarkNotice,
	}},
	{Key: "cuenta", Label: textos.OrgFLogAccount, actions: []string{
		audit.UserDisabled, audit.UserEnabled, audit.UserSuspended, audit.UserUnsuspended, audit.InstanceAdminGranted,
		audit.InstanceAdminRevoked, audit.StorageLimitSet, audit.StorageLimitCleared, audit.AgentLimitSet, audit.AgentLimitCleared,
		"moderation.profile.blank", "moderation.writings.hide", audit.ScimUserCreate, audit.ScimUserUpdate, audit.ScimUserDeactivate,
		audit.ProjectTransferNotice, audit.AccountExported, audit.Exported, audit.AccountRenamed,
	}},
}

// SecurityLogKinds son los grupos, en el orden en que se ofrecen.
func SecurityLogKinds() []SecurityLogKind { return securityLogKinds }

// SecurityLogFilter filtra el registro. Kind vacío es todo; Until es exclusivo.
type SecurityLogFilter struct {
	Kind        string
	From, Until time.Time
	// Credential deja solo lo de un token o autorización propios o de un agente a cargo (sin mirar Kind): lo del registro
	// general y lo que se hizo con esa credencial.
	Credential *uuid.UUID
}

// ValidSecurityLogKind dice si kind es uno de los grupos.
func ValidSecurityLogKind(kind string) bool {
	return slices.ContainsFunc(securityLogKinds, func(k SecurityLogKind) bool { return k.Key == kind })
}

func (f SecurityLogFilter) selection() (prefix string, actions []string) {
	for _, k := range securityLogKinds {
		if f.Kind == "" || f.Kind == k.Key {
			actions = append(actions, k.actions...)
			if k.prefix != "" {
				prefix = k.prefix
			}
		}
	}
	return prefix, actions
}

func (f SecurityLogFilter) normalize(now time.Time) (SecurityLogFilter, error) {
	if f.Kind != "" && !ValidSecurityLogKind(f.Kind) {
		return f, errFijo(KindInvalid, textos.OrgFLogNoKind)
	}
	if f.From.IsZero() {
		f.From = now.AddDate(0, 0, -AuditDefaultDays)
	}
	if f.Until.IsZero() {
		f.Until = now.Add(24 * time.Hour)
	}
	if !f.Until.After(f.From) {
		return f, errFijo(KindInvalid, textos.OrgFLogDates)
	}
	return f, nil
}

// ownLog deja pasar solo a la persona con su propia sesión. Ni un token ni un agente, ni una sesión nacida del SSO de una
// organización y recortada a ella: quien manda en el proveedor puede entrar como la persona. La de la instalación de una sola
// empresa abre la cuenta entera (authz.SSOSession) y lo ve, como ve y autoriza sus tokens.
func ownLog(ctx context.Context, c Caller) error {
	if !c.Actor.IsHuman() || c.Actor.Token != nil {
		return errFijo(KindForbidden, textos.OrgFLogOwn)
	}
	if authz.Narrowed(ctx, c.Actor.ID) {
		return errFijo(KindForbidden, textos.OrgFLogNarrow)
	}
	return nil
}

func ownLogContext(ctx context.Context) context.Context {
	return rls.Maintenance(ctx, "el registro de seguridad de una cuenta cruza sus organizaciones; la consulta filtra por esa persona") // idioma: no, interno
}

func (s *Service) accountLog(ctx context.Context, c Caller, f SecurityLogFilter, before int64, limit int32) ([]store.ListAccountLogRow, error) {
	prefix, actions := f.selection()
	rows, err := s.q.ListAccountLog(ownLogContext(ctx), store.ListAccountLogParams{
		Since: ts(f.From), Until: ts(f.Until), Before: before, Actions: actions, Prefix: prefix, UserID: c.Actor.ID, Lim: limit, Credential: f.Credential,
	})
	for i := range rows {
		// Fuera del registro general solo se enseña de qué credencial fue: el recurso y el detalle pueden nombrar un proyecto
		// que la persona ya no puede leer. Las entradas desde jig y el corte de un acceso no nombran ninguno.
		if a := rows[i].Action; !rows[i].InLog && a != audit.TokenExchanged && a != audit.TokenRejected && a != audit.TokenOrgCut {
			rows[i].ResourceKind, rows[i].ResourceID, rows[i].Detail = "", "", []byte("{}")
		}
		rows[i].Detail = RedactDetail(rows[i].Detail)
		rows[i].ResourceID = redactText(rows[i].ResourceID)
	}
	return rows, err
}

// SecurityLog devuelve una página del registro de quien pregunta: lo más nuevo primero, anterior al id `before`.
func (s *Service) SecurityLog(ctx context.Context, c Caller, f SecurityLogFilter, before int64, limit int32) ([]store.ListAccountLogRow, error) {
	if err := ownLog(ctx, c); err != nil {
		return nil, err
	}
	f, err := f.normalize(s.now())
	if err != nil {
		return nil, err
	}
	if before <= 0 {
		before = 1 << 62
	}
	if limit <= 0 || limit > auditMaxPage {
		limit = 50
	}
	return s.accountLog(ctx, c, f, before, limit)
}

// SecurityLogExport es una descarga ya autorizada y anotada.
type SecurityLogExport struct {
	svc    *Service
	caller Caller
	filter SecurityLogFilter
	before int64
}

// OpenSecurityLogExport autoriza la descarga y deja `audit.exported` antes de entregar nada.
func (s *Service) OpenSecurityLogExport(ctx context.Context, c Caller, f SecurityLogFilter) (*SecurityLogExport, error) {
	if err := ownLog(ctx, c); err != nil {
		return nil, err
	}
	f, err := f.normalize(s.now())
	if err != nil {
		return nil, err
	}
	// Se corta antes de anotar la descarga, para que no salga en ella.
	high, err := s.q.AuditHighWater(ownLogContext(ctx))
	if err != nil {
		return nil, err
	}
	detail := map[string]any{"desde": f.From.UTC().Format(time.RFC3339), "hasta": f.Until.UTC().Format(time.RFC3339), "formato": "csv"}
	if f.Kind != "" {
		detail["tipo"] = f.Kind
	}
	if f.Credential != nil {
		detail["credencial"] = f.Credential.String()
	}
	err = s.tx(ctx, nil, func(q *store.Queries) error {
		return audit.Write(ctx, q, audit.Event{Action: audit.Exported, ResourceKind: "audit", ResourceID: "cuenta", IP: c.IP, Detail: detail}.By(c.Actor))
	})
	if err != nil {
		return nil, err
	}
	return &SecurityLogExport{svc: s, caller: c, filter: f, before: high + 1}, nil
}

// Each entrega las filas, las más nuevas primero, en bloques y hasta AuditExportCap.
func (x *SecurityLogExport) Each(ctx context.Context, fn func(store.ListAccountLogRow) error) error {
	sent, before := 0, x.before
	for sent < AuditExportCap {
		n := min(auditChunk, AuditExportCap-sent)
		rows, err := x.svc.accountLog(ctx, x.caller, x.filter, before, int32(n))
		if err != nil {
			return err
		}
		for _, r := range rows {
			if err := fn(r); err != nil {
				return err
			}
		}
		if len(rows) < n {
			return nil
		}
		sent += len(rows)
		before = rows[len(rows)-1].ID
	}
	return nil
}
