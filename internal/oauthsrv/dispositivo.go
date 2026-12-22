package oauthsrv

// Flujo de dispositivo (RFC 8628) para `jig login` y `jig runner login` (P16 de jig, §6.1; docs/CUENTAS-Y-PERMISOS.md «Máquinas
// conectadas»). La máquina trae su clave DPoP desde la primera petición; una persona aprueba en /dispositivo (dispositivo_aprobar.go);
// la máquina recoge un token de acceso de 5 minutos para jigd y un refresco ligado a su clave, que rota como el de cualquier
// aplicación (token.go) y exige demostrar la clave en cada uso.

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/secret"
	"jighub/internal/store"
	"jighub/internal/tokens"
	"jighub/internal/tope"
)

// Los clientes propios de jig (filas de oauth_apps con `builtin`).
const (
	ClientJig    = "jig"        // `jig login`: actúa como una persona o uno de sus agentes
	ClientRunner = "jig-runner" // `jig runner login`: una máquina que verifica
)

// GrantDeviceCode es la concesión del flujo de dispositivo.
const GrantDeviceCode = "urn:ietf:params:oauth:grant-type:device_code"

// PrefixDevice es el del código de dispositivo, para los escáneres de secretos.
const PrefixDevice = "jh_dvc_"

const (
	DeviceCodeTTL = 10 * time.Minute
	pollInterval  = 5 // segundos; cada `slow_down` suma otros 5 (RFC 8628 §3.5)

	maxPendingPerIP = 20

	// userAlphabet no tiene vocales (no salen palabras) ni caracteres que se confundan: 8 de 20 son 34 bits.
	userAlphabet = "BCDFGHJKLMNPQRSTVWXZ"
	userCodeLen  = 8
)

// VerificationURI es la página donde una persona escribe el código. No se ofrece `verification_uri_complete`: un enlace con el
// código puesto es justo lo que usaría quien quiere que otra persona apruebe su máquina.
func (s *Service) VerificationURI() string { return s.Issuer + "/dispositivo" }

// DeviceResponse es la respuesta de /oauth/device_authorization (RFC 8628 §3.2).
type DeviceResponse struct {
	DeviceCode      string `json:"device_code"`
	UserCode        string `json:"user_code"`
	VerificationURI string `json:"verification_uri"`
	ExpiresIn       int    `json:"expires_in"`
	Interval        int    `json:"interval"`
}

func newUserCode() string {
	b := make([]byte, 0, userCodeLen)
	var one [1]byte
	limit := 256 - 256%len(userAlphabet) // sin sesgo: se descartan los bytes que sobran
	for len(b) < userCodeLen {
		if _, err := rand.Read(one[:]); err != nil {
			panic(err) // sin aleatoriedad no se emite nada
		}
		if int(one[0]) < limit {
			b = append(b, userAlphabet[int(one[0])%len(userAlphabet)])
		}
	}
	return string(b)
}

// FormatUserCode parte el código en dos mitades para leerlo y escribirlo.
func FormatUserCode(c string) string {
	if len(c) != userCodeLen {
		return c
	}
	return c[:4] + "-" + c[4:]
}

// NormalizeUserCode admite minúsculas, espacios y guiones. ok falso: no puede ser un código.
func NormalizeUserCode(raw string) (string, bool) {
	if len(raw) > 40 {
		return "", false
	}
	c := strings.Map(func(r rune) rune {
		if r == '-' || unicode.IsSpace(r) {
			return -1
		}
		return unicode.ToUpper(r)
	}, raw)
	if len(c) != userCodeLen || strings.Trim(c, userAlphabet) != "" {
		return "", false
	}
	return c, true
}

// declared limpia lo que una máquina dice de sí misma: texto corto de una línea.
func declared(v string, max int) string {
	v = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) { // Cf: marcas de dirección que disfrazan el texto
			return -1
		}
		return r
	}, v))
	if utf8.RuneCountInString(v) > max {
		v = string([]rune(v)[:max])
	}
	return v
}

// proof exige exactamente una cabecera DPoP válida para htu.
func (s *Service) proof(r *http.Request, htu string) (string, tokens.JWK, *Error) {
	var none tokens.JWK
	proofs := r.Header.Values("DPoP")
	if len(proofs) != 1 {
		return "", none, oerr(http.StatusBadRequest, "invalid_dpop_proof", "envía una cabecera DPoP firmada con la clave de esta máquina")
	}
	jkt, jwk, err := s.Devices.ProofKey(r.Context(), proofs[0], htu)
	if err != nil {
		if errors.Is(err, tokens.ErrDPoP) {
			return "", none, oerr(http.StatusBadRequest, "invalid_dpop_proof", err.Error())
		}
		return "", none, serverErr()
	}
	return jkt, jwk, nil
}

// HandleDeviceAuthorization es POST /oauth/device_authorization. Parámetros: client_id (`jig` o `jig-runner`), la cabecera DPoP y,
// opcionales, machine_name, machine_os, agent (el agente que la máquina propone) y resource (el jigd).
func (s *Service) HandleDeviceAuthorization(w http.ResponseWriter, r *http.Request) {
	if !s.allow(w, r) {
		return
	}
	if e := readForm(w, r); e != nil {
		writeError(w, e)
		return
	}
	ip := clientIP(r)
	app, e := s.authClient(r, ip)
	if e != nil {
		writeError(w, e)
		return
	}
	if !app.Builtin {
		writeError(w, oerr(http.StatusBadRequest, "unauthorized_client", "el flujo de dispositivo es solo para `jig` y `jig-runner`"))
		return
	}
	jkt, jwk, e := s.proof(r, s.Devices.DeviceAuthorizationURL())
	if e != nil {
		writeError(w, e)
		return
	}
	if app.ClientID == ClientRunner && jwk.Crv != "Ed25519" { // la misma clave firmará los resultados
		writeError(w, oerr(http.StatusBadRequest, "invalid_dpop_proof", "la clave de un runner tiene que ser Ed25519"))
		return
	}
	resource := r.PostForm.Get("resource")
	if resource == "" {
		resource = r.PostForm.Get("audience")
	}
	audience, ok := s.Devices.Audience(resource)
	if !ok {
		writeError(w, oerr(http.StatusBadRequest, "invalid_target", "resource desconocido: indica el jigd (su `audience`)"))
		return
	}
	ctx := r.Context()
	if n, err := s.q.CountPendingDeviceCodesFromIP(ctx, tope.OriginKey(ip)); err != nil {
		writeError(w, serverErr())
		return
	} else if n >= maxPendingPerIP {
		writeError(w, oerr(http.StatusTooManyRequests, "slow_down", "demasiadas peticiones sin aprobar desde esta dirección; espera unos minutos"))
		return
	}
	key, err := marshalJWK(jwk)
	if err != nil {
		writeError(w, serverErr())
		return
	}
	device, user := secret.New(PrefixDevice, secretLen), newUserCode()
	err = s.q.CreateDeviceCode(ctx, store.CreateDeviceCodeParams{
		DeviceHash: secret.Hash(device), UserHash: secret.Hash(user), AppID: app.ID, Jkt: jkt, PublicJwk: key,
		Machine: declared(r.PostForm.Get("machine_name"), 64), MachineOs: declared(r.PostForm.Get("machine_os"), 40),
		AgentHint: declared(r.PostForm.Get("agent"), 40), Ip: ip, UserAgent: declared(r.UserAgent(), 120), Audience: audience,
		ExpiresAt: s.ts(DeviceCodeTTL), IntervalS: pollInterval,
	})
	if err != nil {
		writeError(w, serverErr())
		return
	}
	writeJSON(w, http.StatusOK, DeviceResponse{DeviceCode: device, UserCode: FormatUserCode(user), VerificationURI: s.VerificationURI(),
		ExpiresIn: int(DeviceCodeTTL / time.Second), Interval: pollInterval})
}

// redeemDevice atiende el sondeo de la máquina (RFC 8628 §3.4 y §3.5). jkt es la clave que demostró en esta petición.
func (s *Service) redeemDevice(ctx context.Context, app store.OauthApp, f url.Values, jkt, ip string) (TokenResponse, *Error) {
	var zero TokenResponse
	raw := f.Get("device_code")
	bad := invalidGrant("el código de dispositivo no es válido")
	if !app.Builtin {
		return zero, oerr(http.StatusBadRequest, "unauthorized_client", "el flujo de dispositivo es solo para `jig` y `jig-runner`")
	}
	if len(raw) > 200 || !strings.HasPrefix(raw, PrefixDevice) {
		return zero, bad
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return zero, serverErr()
	}
	defer tx.Rollback(ctx)
	q := store.New(tx)
	code, err := q.GetDeviceCodeForPoll(ctx, secret.Hash(raw))
	if errors.Is(err, pgx.ErrNoRows) {
		return zero, bad
	}
	if err != nil {
		return zero, serverErr()
	}
	if code.AppID != app.ID || code.Jkt != jkt {
		_ = tx.Rollback(ctx) // antes de registrar: el registro pide su propia conexión
		s.au.Log(ctx, audit.Event{Action: audit.DeviceRejected, ResourceKind: "device", ResourceID: code.ID.String(), Result: audit.Denied, IP: ip,
			Detail: map[string]any{"motivo": "otra clave o otro cliente", "cliente": app.ClientID}})
		return zero, bad
	}
	now := s.now()
	switch {
	case code.State == "redeemed":
		return zero, bad
	case code.State == "denied":
		return zero, oerr(http.StatusBadRequest, "access_denied", "la persona rechazó la petición")
	case !code.ExpiresAt.Time.After(now):
		return zero, oerr(http.StatusBadRequest, "expired_token", "el código venció: empieza otra vez")
	case code.State == "pending":
		interval, e := code.IntervalS, oerr(http.StatusBadRequest, "authorization_pending", "todavía no la aprobó nadie")
		if code.LastPollAt.Valid && now.Sub(code.LastPollAt.Time) < time.Duration(interval)*time.Second {
			interval += pollInterval
			e = oerr(http.StatusBadRequest, "slow_down", "sondea más despacio")
		}
		if q.PollDeviceCode(ctx, store.PollDeviceCodeParams{ID: code.ID, LastPollAt: pgTime(now), IntervalS: interval}) != nil || tx.Commit(ctx) != nil {
			return zero, serverErr()
		}
		return zero, e
	}
	if code.GrantID == nil {
		return zero, bad
	}
	grant, err := q.GetOAuthGrant(ctx, *code.GrantID)
	if err != nil {
		return zero, serverErr()
	}
	if grant.RevokedAt.Valid {
		return zero, oerr(http.StatusBadRequest, "access_denied", "la sesión se revocó antes de recogerla")
	}
	in, end := db.WithTx(ctx, tx) // permisos y firma consultan por la conexión que ya tiene tomada la fila
	defer end()
	resp, e := s.issueMachine(in, q, app, grant, ip)
	if e != nil {
		return zero, e
	}
	if grant.RunnerID == nil && q.RevokeReplacedMachineGrants(ctx, store.RevokeReplacedMachineGrantsParams{Jkt: grant.Jkt, Keep: grant.ID}) != nil {
		return zero, serverErr()
	}
	if q.RedeemDeviceCode(ctx, code.ID) != nil || tx.Commit(ctx) != nil {
		return zero, serverErr()
	}
	return resp, nil
}

// refreshMachine es la parte del refresco propia de una máquina: demostrar la clave y emitir para jigd. La rotación y la detección
// de reutilización ya las hizo refresh.
func (s *Service) refreshMachine(ctx context.Context, tx pgx.Tx, app store.OauthApp, row store.GetOAuthRefreshForUpdateRow, jkt, ip string) (TokenResponse, *Error) {
	var zero TokenResponse
	q := store.New(tx)
	grant, err := q.GetOAuthGrant(ctx, row.GrantID)
	if err != nil {
		return zero, serverErr()
	}
	if grant.Jkt == "" || jkt != grant.Jkt { // no se consume ni se revoca: la máquina de verdad sigue pudiendo usarlo
		_ = tx.Rollback(ctx) // antes de registrar: el registro pide su propia conexión
		s.au.Log(ctx, audit.Event{Action: audit.DeviceRejected, ResourceKind: "device", ResourceID: grant.ID.String(), Result: audit.Denied, IP: ip,
			Detail: map[string]any{"motivo": "refresco con otra clave", "cliente": app.ClientID, "máquina": grant.Machine}})
		return zero, invalidGrant("el token de refresco está ligado a otra clave")
	}
	in, end := db.WithTx(ctx, tx)
	defer end()
	resp, e := s.issueMachine(in, q, app, grant, ip) // antes de consumir: si ya no hay derechos, no se gasta
	if e != nil {
		return zero, e
	}
	if q.UseOAuthRefresh(ctx, row.TokenID) != nil || tx.Commit(ctx) != nil {
		return zero, serverErr()
	}
	return resp, nil
}

// issueMachine firma el token de acceso para jigd con el alcance de ahora mismo y crea el siguiente refresco.
func (s *Service) issueMachine(ctx context.Context, q *store.Queries, app store.OauthApp, grant store.OauthGrant, ip string) (TokenResponse, *Error) {
	var zero TokenResponse
	var access string
	var claims tokens.Claims
	if grant.RunnerID != nil {
		runner, err := q.GetRunner(ctx, *grant.RunnerID)
		if err != nil {
			return zero, serverErr()
		}
		scopes, err := s.Runners.Scopes(ctx, runner)
		if err != nil {
			return zero, invalidGrant(err.Error())
		}
		if access, claims, err = s.Devices.RunnerToken(ctx, runner, app.ClientID, grant.Resource, scopes); err != nil {
			return zero, serverErr()
		}
		if err := q.TouchRunner(ctx, store.TouchRunnerParams{ID: runner.ID, LastSeenIp: ip}); err != nil {
			return zero, serverErr()
		}
	} else {
		if grant.ApprovedBy == nil {
			return zero, invalidGrant("la sesión no la aprobó nadie")
		}
		account, scopes, err := s.machineScopes(ctx, grant.UserID, *grant.ApprovedBy, grant.Scopes, grant.ProjectIds)
		if err != nil {
			return zero, invalidGrant(err.Error())
		}
		access, claims, err = s.Devices.AccountToken(ctx, account, *grant.ApprovedBy, app.ClientID, grant.Resource, grant.Jkt, scopes)
		if err != nil {
			return zero, serverErr()
		}
	}
	refresh := secret.New(PrefixRefresh, secretLen)
	exp := s.now().Add(RefreshTTL)
	if limit := grant.CreatedAt.Time.Add(RefreshMax); limit.Before(exp) {
		exp = limit
	}
	if _, err := q.CreateOAuthToken(ctx, store.CreateOAuthTokenParams{GrantID: grant.ID, Kind: "refresh", TokenHash: secret.Hash(refresh),
		Scopes: grant.Scopes, ExpiresAt: pgTime(exp)}); err != nil {
		return zero, serverErr()
	}
	if err := q.TouchOAuthGrant(ctx, store.TouchOAuthGrantParams{ID: grant.ID, LastUsedIp: &ip}); err != nil {
		return zero, serverErr()
	}
	return TokenResponse{AccessToken: access, TokenType: "DPoP", ExpiresIn: int(tokens.AccessTTL / time.Second), RefreshToken: refresh, Scope: claims.Scope}, nil
}

// machineScopes es el alcance de la sesión de una persona o de un agente: lo que la cuenta puede hoy, recortado a lo aprobado y,
// si es un agente, a lo que puede quien lo aprobó. Nunca más que ninguno de los dos.
func (s *Service) machineScopes(ctx context.Context, accountID, approverID uuid.UUID, granted []string, projects []uuid.UUID) (store.User, []string, error) {
	var zero store.User
	account, err := s.q.GetUser(ctx, accountID)
	if err != nil || account.DisabledAt.Valid {
		return zero, nil, errors.New("la cuenta ya no está activa")
	}
	if ok, err := s.az.Usable(ctx, authz.ActorOf(account)); err != nil || !ok {
		return zero, nil, errors.New("quien responde por ese agente ya no tiene acceso")
	}
	limit := authz.TokenScope{Permissions: map[authz.Action]bool{}}
	for _, sc := range granted {
		limit.Permissions[authz.Action(sc)] = true
	}
	if len(projects) > 0 {
		limit.ProjectIDs = map[uuid.UUID]bool{}
		for _, id := range projects {
			limit.ProjectIDs[id] = true
		}
	}
	scopes, err := s.Devices.ProjectScopes(ctx, authz.ActorOf(account).WithToken(limit))
	if err != nil {
		return zero, nil, errors.New("no se pudo calcular el alcance")
	}
	if accountID == approverID {
		return account, scopes, nil
	}
	approver, err := s.q.GetUser(ctx, approverID)
	if err != nil || approver.DisabledAt.Valid {
		return zero, nil, errors.New("quien aprobó la sesión ya no está activo")
	}
	if account.Kind != "agent" || !s.az.Can(ctx, authz.ActorOf(approver), authz.AgentManage, authz.AgentRes(account)) {
		return zero, nil, errors.New("quien aprobó la sesión ya no responde por ese agente")
	}
	theirs, err := s.Devices.ProjectCap(ctx, authz.ActorOf(approver).WithToken(limit))
	if err != nil {
		return zero, nil, errors.New("no se pudo calcular el alcance")
	}
	return account, intersect(scopes, theirs), nil
}

// PruneDevices borra las peticiones de entrada vencidas y las cuentas de intentos viejas.
func (s *Service) PruneDevices(ctx context.Context) error {
	return errors.Join(s.q.PruneDeviceCodes(ctx), s.q.PruneDeviceAttempts(ctx))
}
