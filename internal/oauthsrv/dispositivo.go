package oauthsrv

// Flujo de dispositivo (RFC 8628) para `jig login` y `jig runner login` (P16 de jig, §6.1; docs/CUENTAS-Y-PERMISOS.md «Máquinas
// conectadas»). La máquina trae su clave DPoP desde la primera petición; una persona aprueba en /dispositivo (dispositivo_aprobar.go);
// la máquina recoge un token de acceso de 5 minutos para jigd y un refresco ligado a su clave, que rota como el de cualquier
// aplicación (token.go) y exige demostrar la clave en cada uso.
//
// El programa de terminal (docs/diseno/TERMINAL.md) entra igual, pero recoge el par de tokens de la API y no uno para jigd.

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/apiusage"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/secret"
	"jighub/internal/store"
	"jighub/internal/terminalid"
	"jighub/internal/textos"
	"jighub/internal/tokens"
	"jighub/internal/tope"
)

// Los clientes propios (filas de oauth_apps con `builtin`).
const (
	ClientJig      = "jig"               // `jig login`: actúa como una persona o uno de sus agentes
	ClientRunner   = "jig-runner"        // `jig runner login`: una máquina que verifica
	ClientTerminal = terminalid.ClientID // el programa de terminal: actúa como una persona sobre la API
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
		return "", none, oerr(http.StatusBadRequest, "invalid_dpop_proof", "envía una cabecera DPoP firmada con la clave de esta máquina") // idioma: no
	}
	jkt, jwk, err := s.Devices.ProofKey(r.Context(), proofs[0], htu)
	if err != nil {
		if errors.Is(err, tokens.ErrDPoPHtu) {
			// Lo habitual: se entró por un alias o por otra dirección que no es la de la instalación.
			return "", none, oerr(http.StatusBadRequest, "invalid_dpop_proof", err.Error()+". La dirección de esta instalación es "+s.Issuer+": entra con esa") // idioma: no
		}
		if errors.Is(err, tokens.ErrDPoP) {
			return "", none, oerr(http.StatusBadRequest, "invalid_dpop_proof", err.Error())
		}
		return "", none, serverErr()
	}
	return jkt, jwk, nil
}

// HandleDeviceAuthorization es POST /oauth/device_authorization. Parámetros: client_id (`jig`, `jig-runner` o el del programa de
// terminal), la cabecera DPoP y, opcionales, machine_name, machine_os, agent (el agente que la máquina propone) y resource (el
// jigd; el programa de terminal solo admite la API).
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
		writeError(w, oerr(http.StatusBadRequest, "unauthorized_client", "el flujo de dispositivo es solo para los programas de jighub")) // idioma: no
		return
	}
	jkt, jwk, e := s.proof(r, s.Devices.DeviceAuthorizationURL())
	if e != nil {
		writeError(w, e)
		return
	}
	if app.ClientID == ClientRunner && jwk.Crv != "Ed25519" { // la misma clave firmará los resultados
		writeError(w, oerr(http.StatusBadRequest, "invalid_dpop_proof", "la clave de un runner tiene que ser Ed25519")) // idioma: no
		return
	}
	resource := r.PostForm.Get("resource")
	if resource == "" {
		resource = r.PostForm.Get("audience")
	}
	agent := declared(r.PostForm.Get("agent"), 40)
	var audience string
	var ok bool
	if app.ClientID == ClientTerminal {
		audience, ok, agent = s.APIResource(), resource == "" || resource == s.APIResource(), ""
	} else {
		audience, ok = s.Devices.Audience(resource)
	}
	if !ok {
		writeError(w, oerr(http.StatusBadRequest, "invalid_target", "resource desconocido: indica el jigd (su `audience`)")) // idioma: no
		return
	}
	ctx := r.Context()
	key, err := marshalJWK(jwk)
	if err != nil {
		writeError(w, serverErr())
		return
	}
	device, user := secret.New(PrefixDevice, secretLen), newUserCode()
	full := false
	err = s.tx(ctx, func(q *store.Queries) error {
		origin := tope.OriginKey(ip)
		if err := q.LockOAuthQuota(ctx, "maquina:"+origin); err != nil {
			return err
		}
		n, err := q.CountPendingDeviceCodesFromIP(ctx, origin)
		if err != nil {
			return err
		}
		if full = n >= maxPendingPerIP; full {
			return nil
		}
		return q.CreateDeviceCode(ctx, store.CreateDeviceCodeParams{
			DeviceHash: secret.Hash(device), UserHash: secret.Hash(user), AppID: app.ID, Jkt: jkt, PublicJwk: key,
			Machine: declared(r.PostForm.Get("machine_name"), 64), MachineOs: declared(r.PostForm.Get("machine_os"), 40),
			AgentHint: agent, Ip: ip, UserAgent: declared(r.UserAgent(), 120), Audience: audience,
			ExpiresAt: s.ts(DeviceCodeTTL), IntervalS: pollInterval,
		})
	})
	if err != nil {
		writeError(w, serverErr())
		return
	}
	if full {
		// Cuándo vence la más vieja no se consulta: pasada la vigencia de un código ya no queda ninguna de las de ahora.
		e := oerr(http.StatusTooManyRequests, "slow_down", fmt.Sprintf("llegaste al máximo de %d peticiones sin aprobar desde esta dirección; aprueba o rechaza alguna, o espera: vencen en %s como mucho", maxPendingPerIP, tope.Wait(DeviceCodeTTL))) // idioma: no
		e.Retry = DeviceCodeTTL
		writeError(w, e)
		return
	}
	writeJSON(w, http.StatusOK, DeviceResponse{DeviceCode: device, UserCode: FormatUserCode(user), VerificationURI: s.VerificationURI(),
		ExpiresIn: int(DeviceCodeTTL / time.Second), Interval: pollInterval})
}

// redeemDevice atiende el sondeo de la máquina (RFC 8628 §3.4 y §3.5). jkt es la clave que demostró en esta petición.
func (s *Service) redeemDevice(ctx context.Context, app store.OauthApp, f url.Values, jkt, ip string) (TokenResponse, *Error) {
	var zero TokenResponse
	raw := f.Get("device_code")
	bad := invalidGrant("el código de dispositivo no es válido") // idioma: no
	if !app.Builtin {
		return zero, oerr(http.StatusBadRequest, "unauthorized_client", "el flujo de dispositivo es solo para los programas de jighub") // idioma: no
	}
	if len(raw) > 200 || !strings.HasPrefix(raw, PrefixDevice) {
		return zero, bad
	}
	var asked admission
	if s.Runners != nil { // a jigd se le pregunta sin filas tomadas
		found, err := s.q.RunnerOfDeviceCode(ctx, store.RunnerOfDeviceCodeParams{DeviceHash: secret.Hash(raw), Jkt: jkt})
		if asked, err = s.askAdmission(ctx, found, err); err != nil {
			return zero, serverErr()
		}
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
			Detail: map[string]any{"motivo": "otra clave o otro cliente", "cliente": app.ClientID}}) // idioma: no
		return zero, bad
	}
	now := s.now()
	switch {
	case code.State == "redeemed":
		return zero, bad
	case code.State == "denied":
		return zero, oerr(http.StatusBadRequest, "access_denied", "la persona rechazó la petición") // idioma: no
	case !code.ExpiresAt.Time.After(now):
		return zero, oerr(http.StatusBadRequest, "expired_token", "el código venció: empieza otra vez") // idioma: no
	case code.State == "pending":
		interval, e := code.IntervalS, oerr(http.StatusBadRequest, "authorization_pending", "todavía no la aprobó nadie") // idioma: no
		if code.LastPollAt.Valid && now.Sub(code.LastPollAt.Time) < time.Duration(interval)*time.Second {
			interval += pollInterval
			e = oerr(http.StatusBadRequest, "slow_down", fmt.Sprintf("sondea más despacio: deja al menos %d s entre intentos", interval)) // idioma: no
			e.Retry = time.Duration(interval) * time.Second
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
		return zero, oerr(http.StatusBadRequest, "access_denied", "la sesión se revocó antes de recogerla") // idioma: no
	}
	if grant.RunnerID != nil && *grant.RunnerID != asked.runner { // se aprobó mientras tanto: se le atiende en el próximo sondeo
		return zero, oerr(http.StatusBadRequest, "authorization_pending", "todavía no está lista; sigue sondeando") // idioma: no
	}
	in, end := db.WithTx(ctx, tx) // permisos y firma consultan por la conexión que ya tiene tomada la fila
	defer end()
	if grant.RunnerID == nil { // antes de firmar; si no se llega a dar la sesión nueva, la transacción lo deshace
		since, e := s.replaceMachineGrants(in, tx, q, grant)
		if e != nil {
			return zero, e
		}
		in = since
	}
	resp, e := s.issueMachine(in, q, app, grant, ip, false, asked)
	if e != nil {
		if e.commit && tx.Commit(ctx) != nil {
			return zero, serverErr()
		}
		return zero, e
	}
	if q.RedeemDeviceCode(ctx, code.ID) != nil || tx.Commit(ctx) != nil {
		return zero, serverErr()
	}
	return resp, nil
}

// replaceMachineGrants cierra las otras sesiones hechas con la clave de esta máquina. Si una era de la misma cuenta y cerrarla
// apunta un corte, el corte lleva la hora de ahora y la sesión nueva se firma desde ella: deja sin valor lo de antes y no lo
// que se entrega aquí.
func (s *Service) replaceMachineGrants(ctx context.Context, tx pgx.Tx, q *store.Queries, grant store.OauthGrant) (context.Context, *Error) {
	// Todas a la vez y por id: dos entradas de la misma máquina van una detrás de otra.
	rows, err := tx.Query(ctx, `SELECT id FROM oauth_grants WHERE jkt = $1 AND runner_id IS NULL AND revoked_at IS NULL
		ORDER BY id FOR NO KEY UPDATE`, grant.Jkt)
	if err != nil {
		return ctx, serverErr()
	}
	live, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return ctx, serverErr()
	}
	if !slices.Contains(live, grant.ID) {
		return ctx, oerr(http.StatusBadRequest, "access_denied", "la sesión se revocó antes de recogerla") // idioma: no
	}
	if len(live) == 1 {
		return ctx, nil
	}
	if q.RevokeReplacedMachineGrants(ctx, store.RevokeReplacedMachineGrantsParams{Jkt: grant.Jkt, Keep: grant.ID}) != nil {
		return ctx, serverErr()
	}
	// Lo firmado desde las sesiones cerradas es anterior a este momento: se firmaba con su fila tomada.
	since, from := s.Devices.NextSecond(ctx)
	tag, err := tx.Exec(ctx, `UPDATE jigd_cortes SET antes = $1
		WHERE xid = pg_current_xact_id() AND sub = (SELECT handle FROM users WHERE id = $2)`, from, grant.UserID)
	if err != nil {
		return ctx, serverErr()
	}
	if tag.RowsAffected() == 0 { // no se apuntó ningún corte de esta cuenta: no hay que esperar
		return ctx, nil
	}
	if s.Devices.Reach(ctx, from) != nil {
		return ctx, serverErr()
	}
	return since, nil
}

// refreshMachine es la parte del refresco propia de una máquina: demostrar la clave y emitir para jigd. La rotación y la detección
// de reutilización ya las hizo refresh.
func (s *Service) refreshMachine(ctx context.Context, tx pgx.Tx, app store.OauthApp, row store.GetOAuthRefreshForUpdateRow, jkt, ip string, asked admission) (TokenResponse, *Error) {
	var zero TokenResponse
	q := store.New(tx)
	grant, err := q.GetOAuthGrant(ctx, row.GrantID)
	if err != nil {
		return zero, serverErr()
	}
	if grant.Jkt == "" || jkt != grant.Jkt { // no se consume ni se revoca: la máquina de verdad sigue pudiendo usarlo
		_ = tx.Rollback(ctx) // antes de registrar: el registro pide su propia conexión
		s.au.Log(ctx, audit.Event{Action: audit.DeviceRejected, ResourceKind: "device", ResourceID: grant.ID.String(), Result: audit.Denied, IP: ip,
			Detail: map[string]any{"motivo": "refresco con otra clave", "cliente": app.ClientID, "máquina": grant.Machine}}) // idioma: no
		return zero, invalidGrant("el token de refresco está ligado a otra clave") // idioma: no
	}
	in, end := db.WithTx(ctx, tx)
	defer end()
	resp, e := s.issueMachine(in, q, app, grant, ip, true, asked) // antes de consumir: si ya no hay derechos, no se gasta
	if e != nil {
		if e.commit && tx.Commit(ctx) != nil {
			return zero, serverErr()
		}
		return zero, e
	}
	if q.UseOAuthRefresh(ctx, row.TokenID) != nil || tx.Commit(ctx) != nil {
		return zero, serverErr()
	}
	return resp, nil
}

// issueTerminal da al programa de terminal el par de la API, como a cualquier aplicación: el de acceso vale una hora y el de
// refresco sigue ligado a la clave de la máquina (grant.Jkt). Solo en nombre de la persona que lo aprobó.
func (s *Service) issueTerminal(ctx context.Context, q *store.Queries, grant store.OauthGrant, ip string) (TokenResponse, *Error) {
	var zero TokenResponse
	if grant.RunnerID != nil || grant.ApprovedBy == nil || *grant.ApprovedBy != grant.UserID {
		return zero, invalidGrant("la sesión no la aprobó quien la usa") // idioma: no
	}
	account, err := q.GetUser(ctx, grant.UserID)
	if err != nil || account.DisabledAt.Valid || account.Kind == "agent" {
		return zero, invalidGrant("la cuenta ya no está activa") // idioma: no
	}
	resp, err := s.issuePair(ctx, q, grant.ID, grant.CreatedAt.Time, grant.Scopes, grant.Scopes)
	if err != nil {
		return zero, serverErr()
	}
	if err := q.TouchOAuthGrant(ctx, store.TouchOAuthGrantParams{ID: grant.ID, LastUsedIp: &ip}); err != nil {
		return zero, serverErr()
	}
	resp.account = grant.UserID.String()
	return resp, nil
}

// issueMachine firma el token de acceso para jigd con el alcance de ahora mismo y crea el siguiente refresco. El programa de
// terminal no usa jigd: recibe los tokens de la API.
func (s *Service) issueMachine(ctx context.Context, q *store.Queries, app store.OauthApp, grant store.OauthGrant, ip string, renewing bool, asked admission) (TokenResponse, *Error) {
	var zero TokenResponse
	if grant.RunnerID == nil { // con qué versión de jh o de jig entra la cuenta; un runner es una máquina, no cuenta
		apiusage.IdentifyRenewal(ctx, grant.UserID)
	}
	if app.ClientID == ClientTerminal {
		return s.issueTerminal(ctx, q, grant, ip)
	}
	ctx, errAntes := s.Devices.Antes(ctx) // antes de calcular el alcance (tokens/registro.go)
	if errAntes != nil {
		return zero, serverErr()
	}
	var access string
	var claims tokens.Claims
	if grant.RunnerID != nil {
		runner, err := q.GetRunner(ctx, *grant.RunnerID)
		if err != nil {
			return zero, serverErr()
		}
		scopes, err := s.Runners.SessionScopes(ctx, runner, grant.ID)
		if err != nil {
			return zero, invalidGrant(err.Error())
		}
		if e := s.stillAdmitted(ctx, q, runner, asked); e != nil {
			return zero, e
		}
		// A un token sin alcance jig le contesta «no tiene el alcance all:run», sin decir por qué y sin fin. Se dice aquí una
		// vez, sin gastar el refresco; después recibe un alcance que no abre nada y espera callado a que le asignen uno.
		if len(scopes) > 0 {
			s.idleTold.Delete(grant.ID)
		} else {
			if renewing {
				if _, told := s.idleTold.LoadOrStore(grant.ID, true); !told {
					// `jig runner` solo escribe el campo `error`: la frase va ahí.
					msg := "este runner no tiene ningún proyecto asignado (o quien lo registró ya no los administra): asígnale uno en " + // idioma: no
						s.Issuer + "/ajustes/maquinas; no hace falta reiniciarlo" // idioma: no
					return zero, oerr(http.StatusBadRequest, msg, msg)
				}
			}
			scopes = tokens.IdleRunnerScopes()
		}
		if access, claims, err = s.Devices.RunnerToken(ctx, runner, app.ClientID, grant.Resource, scopes); err != nil {
			return zero, serverErr()
		}
		if err := q.TouchRunner(ctx, store.TouchRunnerParams{ID: runner.ID, LastSeenIp: ip}); err != nil {
			return zero, serverErr()
		}
	} else {
		if grant.ApprovedBy == nil {
			return zero, invalidGrant("la sesión no la aprobó nadie") // idioma: no
		}
		account, scopes, err := s.machineScopes(ctx, grant.ID, grant.UserID, *grant.ApprovedBy, grant.Scopes, grant.ProjectIds, grant.CreatedAt.Time)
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
	return TokenResponse{AccessToken: access, TokenType: "DPoP", ExpiresIn: int(claims.Exp - claims.Iat), RefreshToken: refresh, Scope: claims.Scope, account: grant.UserID.String()}, nil
}

// admissionRetry es cuánto se pide esperar a un runner cuando jig no contesta.
const admissionRetry = 30 * time.Second

// admission es lo que jigd contestó sobre un runner, preguntado antes de abrir la transacción: con filas tomadas no se llama
// a la red.
type admission struct {
	runner uuid.UUID // uuid.Nil: no se preguntó por ninguno
	denied bool
	err    error
}

// askAdmission pregunta a jigd por el runner que devolvió la consulta (found es su error; sin filas, no hay por quién
// preguntar).
func (s *Service) askAdmission(ctx context.Context, runner store.Runner, found error) (admission, error) {
	if errors.Is(found, pgx.ErrNoRows) {
		return admission{}, nil
	}
	if found != nil {
		return admission{}, found
	}
	a := admission{runner: runner.ID}
	a.denied, a.err = s.Runners.Denied(ctx, runner)
	return a, nil
}

// stillAdmitted decide, con lo que jigd contestó, si se da o renueva el token de un runner: que no lo tenga revocado
// (`jig runner revoke` no pasa por jighub). Si lo tiene, queda revocado también aquí. Si jigd no contestó no se da nada y el
// refresco no se gasta: no es invalid_grant, así que el runner lo vuelve a intentar.
func (s *Service) stillAdmitted(ctx context.Context, q *store.Queries, runner store.Runner, asked admission) *Error {
	if asked.runner != runner.ID || asked.err != nil {
		slog.WarnContext(ctx, "oauth: no se pudo comprobar en jigd si el runner sigue admitido", "runner", runner.ID, "error", asked.err)                      // idioma: no
		e := oerr(http.StatusServiceUnavailable, "temporarily_unavailable", "no se pudo comprobar con jig que este runner siga admitido; vuelve a intentarlo") // idioma: no
		e.Retry = admissionRetry
		return e
	}
	if !asked.denied {
		return nil
	}
	if err := s.Runners.RecordDenied(ctx, q, runner); err != nil {
		slog.ErrorContext(ctx, "oauth: no se pudo anotar un runner revocado en jig", "runner", runner.ID, "error", err) // idioma: no
		return serverErr()
	}
	e := invalidGrant("este runner está revocado en el servidor de jig") // idioma: no
	e.commit = true
	return e
}

// Los «no» de machineScopes: al renovar van al protocolo (en español) y al aprobar los enseña la web en su idioma.
var (
	errAccountGone            = idioma.NuevoError(textos.CuentasConectarCuentaInactiva)
	errResponsibleGone        = idioma.NuevoError(textos.CuentasConectarResponsableSin)
	errApproverGone           = idioma.NuevoError(textos.CuentasConectarAprobadorInactivo)
	errApproverNotResponsible = idioma.NuevoError(textos.CuentasConectarAprobadorNoResponde)
	errNoScope                = idioma.NuevoError(textos.CuentasConectarSinAlcance)
	errTokenTooLong           = idioma.NuevoError(textos.CuentasConectarCredencialLarga)
)

// machineScopes es el alcance de la sesión de una persona o de un agente: lo que la cuenta puede hoy, recortado a lo aprobado y,
// si es un agente, a lo que puede quien lo aprobó. Nunca más que ninguno de los dos. grantID es la sesión, con la que rige la
// autorización por SSO; uuid.Nil al aprobar, cuando todavía no existe y el alcance solo se enseña.
func (s *Service) machineScopes(ctx context.Context, grantID, accountID, approverID uuid.UUID, granted []string, projects []uuid.UUID, born time.Time) (store.User, []string, error) {
	var zero store.User
	account, err := s.q.GetUser(ctx, accountID)
	if err != nil || account.DisabledAt.Valid {
		return zero, nil, errAccountGone
	}
	if ok, err := s.az.Usable(ctx, authz.ActorOf(account)); err != nil || !ok {
		return zero, nil, errResponsibleGone
	}
	// La sesión se renueva sola: el tope de días se cuenta desde que se aprobó.
	limit := authz.TokenScope{ID: grantID, Pending: grantID == uuid.Nil, Permissions: map[authz.Action]bool{}, Born: born}
	for _, sc := range granted {
		limit.Permissions[authz.Action(sc)] = true
	}
	// Este límite solo sirve para calcular alcances hacia jig. Con permiso para entrar cambios, quien además mantiene el proyecto
	// puede pedir una verificación (scope.VerifyNow); no da ningún otro ajuste.
	if limit.Permissions[authz.ProjectLand] {
		limit.Permissions[authz.ProjectSettings] = true
	}
	if len(projects) > 0 {
		limit.ProjectIDs = map[uuid.UUID]bool{}
		for _, id := range projects {
			limit.ProjectIDs[id] = true
		}
	}
	var approver store.User
	if accountID != approverID {
		approver, err = s.q.GetUser(ctx, approverID)
		if err != nil || approver.DisabledAt.Valid {
			return zero, nil, errApproverGone
		}
		if account.Kind != "agent" || !s.az.Can(ctx, authz.ActorOf(approver), authz.AgentManage, authz.AgentRes(account)) {
			return zero, nil, errApproverNotResponsible
		}
	}
	allowed := func(limit authz.TokenScope) ([]string, error) {
		scopes, err := s.Devices.ProjectScopes(ctx, authz.ActorOf(account).WithToken(limit))
		if err != nil || accountID == approverID {
			return scopes, err
		}
		theirs, err := s.Devices.ProjectCap(ctx, authz.ActorOf(approver).WithToken(limit))
		if err != nil {
			return nil, err
		}
		return intersect(scopes, theirs), nil
	}
	scopes, err := allowed(limit)
	if err != nil {
		return zero, nil, errNoScope
	}
	// Sin nada solo por el tope de días: se dice, en vez de renovar una sesión que no sirve.
	if len(scopes) == 0 {
		undated := limit
		undated.Born = time.Time{}
		would, err := allowed(undated)
		if err != nil {
			return zero, nil, errNoScope
		}
		if len(would) > 0 {
			return zero, nil, errTokenTooLong
		}
	}
	return account, scopes, nil
}

// PruneDevices borra las peticiones de entrada vencidas y las cuentas de intentos viejas.
func (s *Service) PruneDevices(ctx context.Context) error {
	return errors.Join(s.q.PruneDeviceCodes(ctx), s.q.PruneDeviceAttempts(ctx))
}
