package oauthsrv

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/secret"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// Tipos de concesión que atiende /oauth/token. El intercambio de tokens (RFC 8693) y el de CI siguen en internal/tokens.
const (
	GrantAuthorizationCode = "authorization_code"
	GrantRefreshToken      = "refresh_token"
)

// TokenResponse es la respuesta de /oauth/token (RFC 6749 §5.1).
type TokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	RefreshToken string `json:"refresh_token,omitempty"`
	Scope        string `json:"scope"`
	// account es de quién es la concesión, para contarla.
	account string
}

// readForm lee un cuerpo application/x-www-form-urlencoded pequeño (RFC 6749 §3.2). El cuerpo se vuelve a poder leer: r.Form y
// r.PostForm quedan llenos, así que el siguiente manejador no tiene que parsearlo otra vez.
func readForm(w http.ResponseWriter, r *http.Request) *Error {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/x-www-form-urlencoded") {
		return oerr(http.StatusBadRequest, "invalid_request", "usa Content-Type: application/x-www-form-urlencoded")
	}
	if err := r.ParseForm(); err != nil {
		return oerr(http.StatusBadRequest, "invalid_request", "formulario ilegible")
	}
	return nil
}

// TokenRoute envuelve el manejador de POST /oauth/token que ya existe (intercambio de tokens): las concesiones authorization_code y
// refresh_token las atiende este servidor; cualquier otra pasa al manejador de siempre sin cambios.
func (s *Service) TokenRoute(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			next.ServeHTTP(w, r)
			return
		}
		ct := r.Header.Get("Content-Type")
		if !strings.HasPrefix(ct, "application/x-www-form-urlencoded") {
			next.ServeHTTP(w, r)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
		if err := r.ParseForm(); err != nil {
			next.ServeHTTP(w, r)
			return
		}
		switch r.PostForm.Get("grant_type") {
		case GrantAuthorizationCode, GrantRefreshToken, GrantDeviceCode:
			s.handleToken(w, r)
		default:
			next.ServeHTTP(w, r)
		}
	})
}

func (s *Service) allow(w http.ResponseWriter, r *http.Request) bool {
	if s.Allow == nil {
		return true
	}
	over, retry, ok := s.Allow(clientIP(r))
	if !ok {
		e := oerr(http.StatusTooManyRequests, "slow_down", over)
		e.Retry = retry
		writeError(w, e)
	}
	return ok
}

func (s *Service) handleToken(w http.ResponseWriter, r *http.Request) {
	if !s.allow(w, r) {
		return
	}
	ip := clientIP(r)
	app, e := s.authClient(r, ip)
	if e != nil {
		writeError(w, e)
		return
	}
	var jkt string
	if app.Builtin { // las máquinas demuestran su clave en cada petición, antes de mirar nada
		if jkt, _, e = s.proof(r, s.Devices.TokenURL()); e != nil {
			writeError(w, e)
			return
		}
	}
	var resp TokenResponse
	switch r.PostForm.Get("grant_type") {
	case GrantAuthorizationCode:
		resp, e = s.exchangeCode(r.Context(), app, r.PostForm, ip)
	case GrantDeviceCode:
		resp, e = s.redeemDevice(r.Context(), app, r.PostForm, jkt, ip)
	default:
		resp, e = s.refresh(r.Context(), app, r.PostForm, jkt, ip)
	}
	if e != nil {
		writeError(w, e)
		return
	}
	if s.Granted != nil && resp.account != "" {
		s.Granted(r.Context(), ip, resp.account)
	}
	writeJSON(w, http.StatusOK, resp)
}

// ---- autenticación del cliente (RFC 6749 §2.3) ----

// authClient identifica a la aplicación que llama: con client_secret_basic o client_secret_post si es confidencial; por client_id
// si es pública (entonces PKCE es lo que la protege). Los fallos se cuentan por cliente: pasado el tope, el cliente espera.
func (s *Service) authClient(r *http.Request, ip string) (store.OauthApp, *Error) {
	ctx := r.Context()
	id, pass, basic := r.BasicAuth()
	if basic {
		var err1, err2 error
		id, err1 = url.QueryUnescape(id)
		pass, err2 = url.QueryUnescape(pass)
		if err1 != nil || err2 != nil {
			return store.OauthApp{}, oerr(http.StatusUnauthorized, "invalid_client", "credenciales de cliente ilegibles") // idioma: no
		}
		if r.PostForm.Get("client_secret") != "" {
			return store.OauthApp{}, oerr(http.StatusBadRequest, "invalid_request", "usa un solo método para autenticar al cliente") // idioma: no
		}
	} else {
		id, pass = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	}
	if id == "" || len(id) > 100 {
		return store.OauthApp{}, oerr(http.StatusUnauthorized, "invalid_client", "falta client_id")
	}
	now := s.now()
	failKey := id + "|" + tope.OriginKey(ip) // por cliente y dirección: quien adivina secretos no puede dejar fuera al cliente de verdad
	if d := s.fails.wait(failKey, now); d > 0 {
		e := oerr(http.StatusTooManyRequests, "invalid_client", fmt.Sprintf("demasiados intentos fallidos de este cliente (el máximo es de %d %s); espera %s", s.fails.max, tope.Every(s.fails.window), tope.Wait(d))) // idioma: no
		e.Retry = d
		return store.OauthApp{}, e
	}
	reject := func(why string, app *store.OauthApp) (store.OauthApp, *Error) {
		s.fails.fail(failKey, now)
		ev := audit.Event{Action: audit.OAuthTokenRejected, ResourceKind: "oauth_app", Result: audit.Denied, IP: ip, Detail: map[string]any{"motivo": why, "cliente": id}}
		if app != nil {
			ev.ResourceID = app.ID.String()
			ev.OrgID = app.OwnerOrgID
		}
		s.au.Log(ctx, ev)
		return store.OauthApp{}, oerr(http.StatusUnauthorized, "invalid_client", "el cliente no se pudo autenticar") // idioma: no
	}
	app, err := s.q.GetOAuthAppByClientID(ctx, id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return reject("cliente desconocido", nil)
		}
		return store.OauthApp{}, serverErr()
	}
	if app.Confidential {
		if pass == "" || !clientSecretOK(app, pass, now) {
			return reject("secreto de cliente", &app) // idioma: no
		}
		s.noteSecretUse(r.Context(), app.ID, ip) // uso_del_secreto.go
	} else if pass != "" {
		return reject("un cliente público no lleva secreto", &app) // idioma: no
	}
	return app, nil
}

// clientSecretOK acepta el secreto vigente y, durante un día desde que se rotó, el anterior.
func clientSecretOK(app store.OauthApp, pass string, now time.Time) bool {
	h := secret.Hash(pass)
	if secret.Equal(h, app.SecretHash) {
		return true
	}
	return app.PreviousSecretUntil.Valid && now.Before(app.PreviousSecretUntil.Time) && secret.Equal(h, app.PreviousSecretHash)
}

// ---- PKCE (RFC 7636) ----

func s256(verifier string) string {
	h := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(h[:])
}

func pkceOK(verifier, challenge string) bool {
	if !verifierRe.MatchString(verifier) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(s256(verifier)), []byte(challenge)) == 1
}

// ---- authorization_code ----

func invalidGrant(desc string) *Error { return oerr(http.StatusBadRequest, "invalid_grant", desc) }

func (s *Service) exchangeCode(ctx context.Context, app store.OauthApp, f url.Values, ip string) (TokenResponse, *Error) {
	var zero TokenResponse
	raw := f.Get("code")
	if raw == "" || len(raw) > 200 || !strings.HasPrefix(raw, PrefixCode) {
		return zero, invalidGrant("el código no es válido, venció o ya se usó") // idioma: no
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return zero, serverErr()
	}
	defer tx.Rollback(ctx)
	q := store.New(tx)
	code, err := q.GetOAuthCodeForUpdate(ctx, secret.Hash(raw))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return zero, invalidGrant("el código no es válido, venció o ya se usó") // idioma: no
		}
		return zero, serverErr()
	}
	commitAnd := func(e *Error) (TokenResponse, *Error) { // deja hechos los cambios (código quemado, familia revocada) y falla
		if err := tx.Commit(ctx); err != nil {
			return zero, serverErr()
		}
		return zero, e
	}
	if code.UsedAt.Valid { // un código se canjea una vez: usarlo otra vez es un robo o un error, y lo que salió de él se revoca
		if code.GrantID != nil {
			if _, err := s.revokeFamily(ctx, q, *code.GrantID, "reutilización del código de autorización", ip, true); err != nil { // idioma: no
				return zero, serverErr()
			}
		}
		return commitAnd(invalidGrant("el código no es válido, venció o ya se usó")) // idioma: no
	}
	if code.AppID != app.ID {
		// el código se emitió a otra aplicación: quien lo presenta no es su destinatario. Se quema, por si lo robaron.
		_ = q.UseOAuthCode(ctx, store.UseOAuthCodeParams{ID: code.ID})
		resp, e := commitAnd(invalidGrant("el código no es válido, venció o ya se usó")) // idioma: no
		// Después de soltar la transacción: el registro pide su propia conexión.
		s.au.Log(ctx, audit.Event{Action: audit.OAuthTokenRejected, ResourceKind: "oauth_app", ResourceID: app.ID.String(), Result: audit.Denied, IP: ip,
			Detail: map[string]any{"motivo": "código de otra aplicación", "cliente": app.ClientID}}) // idioma: no
		return resp, e
	}
	burn := func(why string) (TokenResponse, *Error) {
		_ = q.UseOAuthCode(ctx, store.UseOAuthCodeParams{ID: code.ID})
		resp, e := commitAnd(invalidGrant(why))
		s.au.Log(ctx, audit.Event{OrgID: app.OwnerOrgID, ActorID: code.UserID, ActorKind: "person", Action: audit.OAuthTokenRejected, ResourceKind: "oauth_app",
			ResourceID: app.ID.String(), Result: audit.Denied, IP: ip, Detail: map[string]any{"motivo": why, "cliente": app.ClientID}})
		return resp, e
	}
	if !code.ExpiresAt.Time.After(s.now()) {
		return burn("el código venció") // idioma: no
	}
	if f.Get("redirect_uri") != code.RedirectUri {
		return burn("redirect_uri no coincide con el de la petición de autorización") // idioma: no
	}
	if !pkceOK(f.Get("code_verifier"), code.CodeChallenge) {
		return burn("code_verifier no corresponde al code_challenge") // idioma: no
	}
	resource, e := s.checkResource(f["resource"])
	if e != nil {
		return commitAnd(e)
	}
	if resource != "" && s.audienceOf(resource) != s.audienceOf(code.Resource) {
		return burn("resource no coincide con el de la petición de autorización") // idioma: no
	}
	user, err := q.GetUser(ctx, code.UserID)
	if err != nil || user.DisabledAt.Valid {
		return burn("la cuenta ya no está activa") // idioma: no
	}
	grant, err := q.CreateOAuthGrant(ctx, store.CreateOAuthGrantParams{AppID: app.ID, UserID: user.ID, Scopes: code.Scopes, OrgIds: code.OrgIds, ProjectIds: code.ProjectIds, Resource: code.Resource})
	if err != nil {
		return zero, serverErr()
	}
	if _, err := q.TrimOAuthGrants(ctx, store.TrimOAuthGrantsParams{AppID: app.ID, UserID: user.ID, Offset: maxGrantsApp}); err != nil {
		return zero, serverErr()
	}
	if err := q.UseOAuthCode(ctx, store.UseOAuthCodeParams{ID: code.ID, GrantID: &grant.ID}); err != nil {
		return zero, serverErr()
	}
	resp, err := s.issuePair(ctx, q, grant.ID, grant.CreatedAt.Time, code.Scopes, code.Scopes)
	if err != nil {
		return zero, serverErr()
	}
	if err := s.auditGrant(ctx, q, audit.OAuthGrantCreated, user.ID, app, grant, ip); err != nil {
		return zero, serverErr()
	}
	if err := tx.Commit(ctx); err != nil {
		return zero, serverErr()
	}
	accounts.MailPendingApproval(ctx, s.q, grant.ID)
	resp.account = user.ID.String()
	return resp, nil
}

// issuePair crea el par de tokens de una autorización. El de refresco vence a los 30 días o, si antes, cuando la autorización
// cumple su tope de vida.
func (s *Service) issuePair(ctx context.Context, q *store.Queries, grantID uuid.UUID, grantCreated time.Time, accessScopes, refreshScopes []string) (TokenResponse, error) {
	access, refresh := secret.New(PrefixAccess, secretLen), secret.New(PrefixRefresh, secretLen)
	if _, err := q.CreateOAuthToken(ctx, store.CreateOAuthTokenParams{GrantID: grantID, Kind: "access", TokenHash: secret.Hash(access), Scopes: accessScopes, ExpiresAt: s.ts(AccessTTL)}); err != nil {
		return TokenResponse{}, err
	}
	exp := s.now().Add(RefreshTTL)
	if cap := grantCreated.Add(RefreshMax); cap.Before(exp) {
		exp = cap
	}
	if _, err := q.CreateOAuthToken(ctx, store.CreateOAuthTokenParams{GrantID: grantID, Kind: "refresh", TokenHash: secret.Hash(refresh), Scopes: refreshScopes,
		ExpiresAt: pgTime(exp)}); err != nil {
		return TokenResponse{}, err
	}
	return TokenResponse{AccessToken: access, TokenType: "Bearer", ExpiresIn: int(AccessTTL / time.Second), RefreshToken: refresh, Scope: strings.Join(accessScopes, " ")}, nil
}

// ---- refresh_token ----

func (s *Service) refresh(ctx context.Context, app store.OauthApp, f url.Values, jkt, ip string) (TokenResponse, *Error) {
	var zero TokenResponse
	raw := f.Get("refresh_token")
	if raw == "" || len(raw) > 200 || !strings.HasPrefix(raw, PrefixRefresh) {
		return zero, invalidGrant("el token de refresco no es válido, venció o se revocó") // idioma: no
	}
	var asked admission
	if app.Builtin && s.Runners != nil { // a jigd se le pregunta sin filas tomadas
		found, err := s.q.RunnerOfRefresh(ctx, store.RunnerOfRefreshParams{TokenHash: secret.Hash(raw), Jkt: jkt, AppID: app.ID})
		if asked, err = s.askAdmission(ctx, found, err); err != nil {
			return zero, serverErr()
		}
	}
	if app.Builtin && app.ClientID != ClientTerminal && s.trasElCorte(ctx, secret.Hash(raw)) != nil { // antes de tomar filas: puede esperar
		return zero, serverErr()
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return zero, serverErr()
	}
	defer tx.Rollback(ctx)
	q := store.New(tx)
	// Primero el runner y la autorización, después el token (oauth.sql).
	if q.LockRunnerOfRefresh(ctx, secret.Hash(raw)) != nil || q.LockGrantOfRefresh(ctx, secret.Hash(raw)) != nil {
		return zero, serverErr()
	}
	row, err := q.GetOAuthRefreshForUpdate(ctx, secret.Hash(raw))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return zero, invalidGrant("el token de refresco no es válido, venció o se revocó") // idioma: no
		}
		return zero, serverErr()
	}
	commitAnd := func(e *Error) (TokenResponse, *Error) {
		if err := tx.Commit(ctx); err != nil {
			return zero, serverErr()
		}
		return zero, e
	}
	if row.AppID != app.ID {
		_ = tx.Rollback(ctx) // antes de registrar: el registro pide su propia conexión
		s.au.Log(ctx, audit.Event{Action: audit.OAuthTokenRejected, ResourceKind: "oauth_app", ResourceID: app.ID.String(), Result: audit.Denied, IP: ip,
			Detail: map[string]any{"motivo": "refresco de otra aplicación", "cliente": app.ClientID}}) // idioma: no
		return zero, invalidGrant("el token de refresco no es válido, venció o se revocó") // idioma: no
	}
	if row.GrantRevokedAt.Valid || row.TokenRevokedAt.Valid {
		return zero, invalidGrant("el token de refresco no es válido, venció o se revocó") // idioma: no
	}
	if row.TokenUsedAt.Valid { // ya se canjeó: quien lo presenta ahora lo copió. Se revoca toda la familia, también al titular legítimo.
		runner, err := s.revokeFamily(ctx, q, row.GrantID, "reutilización del token de refresco", ip, true) // idioma: no
		if err != nil {
			return zero, serverErr()
		}
		resp, e := commitAnd(invalidGrant("el token de refresco no es válido, venció o se revocó")) // idioma: no
		s.notifyRunner(ctx, runner, "reutilización del token de refresco")                          // idioma: no
		return resp, e
	}
	if !row.TokenExpiresAt.Time.After(s.now()) {
		return zero, invalidGrant("el token de refresco venció") // idioma: no
	}
	user, err := q.GetUser(ctx, row.UserID)
	if err != nil || user.DisabledAt.Valid {
		return zero, invalidGrant("la cuenta ya no está activa") // idioma: no
	}
	if app.Builtin {
		return s.refreshMachine(ctx, tx, app, row, jkt, ip, asked)
	}
	// Lo que la aplicación ya no puede llevar, tampoco lo recupera al refrescar.
	scopes := intersect(row.TokenScopes, s.appCap(app.Dynamic, row.Resource, app.Scopes))
	if len(scopes) == 0 {
		return zero, invalidGrant("la aplicación ya no tiene los permisos de esta autorización") // idioma: no
	}
	access := scopes
	if want := strings.Fields(f.Get("scope")); len(want) > 0 { // RFC 6749 §6: se puede pedir menos, nunca más
		if !subset(want, scopes) {
			return zero, oerr(http.StatusBadRequest, "invalid_scope", "no se puede pedir más de lo que se autorizó") // idioma: no
		}
		access = intersect(scopes, want)
	}
	if err := q.UseOAuthRefresh(ctx, row.TokenID); err != nil {
		return zero, serverErr()
	}
	resp, err := s.issuePair(ctx, q, row.GrantID, row.GrantCreatedAt.Time, access, scopes)
	if err != nil {
		return zero, serverErr()
	}
	if err := tx.Commit(ctx); err != nil {
		return zero, serverErr()
	}
	resp.account = user.ID.String()
	return resp, nil
}

// revokeFamily anula una autorización y todos sus tokens. Con alert deja la alerta en la auditoría de la persona. Si la sesión era
// de un runner, el runner queda revocado y se devuelve su id para avisar a jigd cuando la transacción esté hecha (notifyRunner).
func (s *Service) revokeFamily(ctx context.Context, q *store.Queries, grantID uuid.UUID, reason, ip string, alert bool) (uuid.UUID, error) {
	g, err := q.GetOAuthGrant(ctx, grantID)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, nil
	}
	if err != nil {
		return uuid.Nil, err
	}
	var runner uuid.UUID
	if g.RunnerID != nil { // el runner antes que la autorización y sus tokens (oauth.sql)
		n, err := q.RevokeRunner(ctx, store.RevokeRunnerParams{ID: *g.RunnerID, RevokedReason: reason})
		if err != nil {
			return uuid.Nil, err
		}
		if n > 0 {
			runner = *g.RunnerID
		}
	}
	if _, err := q.RevokeOAuthGrant(ctx, store.RevokeOAuthGrantParams{ID: grantID, RevokedReason: reason}); err != nil {
		return uuid.Nil, err
	}
	if err := q.RevokeOAuthTokensOfGrant(ctx, grantID); err != nil {
		return uuid.Nil, err
	}
	if g.Jkt != "" { // sesión de una máquina: se avisa a quien la aprobó (un agente no recibe avisos)
		ev := audit.Event{ActorKind: "person", Action: audit.DeviceRevoked, ResourceKind: "device", ResourceID: g.ID.String(), IP: ip,
			Detail: map[string]any{"máquina": g.Machine, "motivo": reason}} // idioma: no
		if g.ApprovedBy != nil {
			ev.ActorID = *g.ApprovedBy
		}
		if alert {
			ev.Action = audit.DeviceReuse
		}
		return runner, audit.Write(ctx, q, ev)
	}
	app, err := q.GetOAuthApp(ctx, g.AppID)
	if err != nil {
		return uuid.Nil, err
	}
	action := audit.OAuthGrantRevoked
	if alert {
		action = audit.OAuthTokenReuse
	}
	return uuid.Nil, s.auditGrantDetail(ctx, q, action, g.UserID, app, g, ip, map[string]any{"motivo": reason})
}

// notifyRunner avisa a jigd de un runner que se acaba de revocar; uuid.Nil no hace nada.
func (s *Service) notifyRunner(ctx context.Context, runner uuid.UUID, reason string) {
	if runner != uuid.Nil && s.Runners != nil {
		s.Runners.Notify(ctx, runner, reason)
	}
}

func (s *Service) auditGrant(ctx context.Context, q *store.Queries, action string, actor uuid.UUID, app store.OauthApp, g store.OauthGrant, ip string) error {
	return s.auditGrantDetail(ctx, q, action, actor, app, g, ip, nil)
}

// auditGrantDetail escribe el evento de una autorización: uno por cada organización a la que se limita (para que su auditoría lo
// vea) o uno solo si vale para todo lo de la persona. Nunca lleva secretos.
func (s *Service) auditGrantDetail(ctx context.Context, q *store.Queries, action string, actor uuid.UUID, app store.OauthApp, g store.OauthGrant, ip string, extra map[string]any) error {
	detail := func() map[string]any {
		d := map[string]any{"aplicación": app.Name, "cliente": app.ClientID, "alcances": g.Scopes, "organizaciones": len(g.OrgIds), "proyectos": len(g.ProjectIds), "todo": len(g.OrgIds)+len(g.ProjectIds) == 0} // idioma: no
		for k, v := range extra {
			d[k] = v
		}
		return d
	}
	ev := audit.Event{ActorID: actor, ActorKind: "person", Action: action, ResourceKind: "oauth_grant", ResourceID: g.ID.String(), IP: ip}
	if len(g.OrgIds) == 0 {
		ev.Detail = detail()
		return audit.Write(ctx, q, ev)
	}
	for _, id := range g.OrgIds {
		id := id
		ev.OrgID, ev.Detail = &id, detail()
		if err := audit.Write(ctx, q, ev); err != nil {
			return err
		}
	}
	return nil
}
