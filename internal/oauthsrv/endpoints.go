package oauthsrv

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/secret"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// ---- revocación (RFC 7009) ----

// HandleRevoke es POST /oauth/revoke. Revocar un token de refresco revoca toda la autorización; revocar uno de acceso, solo ese.
// Responde 200 también ante un token desconocido o de otra aplicación: no dice si existe.
func (s *Service) HandleRevoke(w http.ResponseWriter, r *http.Request) {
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
	raw := r.PostForm.Get("token")
	if raw == "" {
		writeError(w, oerr(http.StatusBadRequest, "invalid_request", "falta token"))
		return
	}
	ctx := r.Context()
	if len(raw) <= 200 && (strings.HasPrefix(raw, PrefixAccess) || strings.HasPrefix(raw, PrefixRefresh)) {
		row, err := s.q.GetOAuthTokenByHash(ctx, secret.Hash(raw))
		if err == nil && row.AppID == app.ID {
			// Suelta de la petición y, para la familia, en una transacción: la revocación y su línea de auditoría no quedan a medias.
			dctx, cancel := audit.Detach(ctx)
			defer cancel()
			var runner uuid.UUID
			if row.Kind == "refresh" {
				err = s.tx(dctx, func(q *store.Queries) (err error) {
					runner, err = s.revokeFamily(dctx, q, row.GrantID, "revocada por la aplicación", ip, false) // idioma: no
					return err
				})
			} else {
				err = s.q.RevokeOAuthToken(dctx, row.TokenID)
			}
			if err != nil {
				slog.ErrorContext(ctx, "oauth: no se pudo revocar", "autorización", row.GrantID, "error", err)
				writeError(w, serverErr())
				return
			}
			s.notifyRunner(ctx, runner, "cerrada desde la máquina") // idioma: no
			s.au.Log(ctx, audit.Event{OrgID: app.OwnerOrgID, ActorID: row.UserID, ActorKind: "person", Action: audit.OAuthTokenRevoked, ResourceKind: "oauth_grant",
				ResourceID: row.GrantID.String(), IP: ip, Detail: map[string]any{"aplicación": app.Name, "cliente": app.ClientID, "clase": row.Kind, "familia": row.Kind == "refresh"}}) // idioma: no
		} else if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			writeError(w, serverErr())
			return
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
}

// ---- introspección (RFC 7662) ----

// HandleIntrospect es POST /oauth/introspect. Solo una aplicación confidencial puede preguntar, y solo por sus propios tokens.
func (s *Service) HandleIntrospect(w http.ResponseWriter, r *http.Request) {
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
	if !app.Confidential {
		writeError(w, oerr(http.StatusUnauthorized, "invalid_client", "solo una aplicación confidencial puede introspeccionar tokens")) // idioma: no
		return
	}
	inactive := map[string]any{"active": false}
	raw := r.PostForm.Get("token")
	if raw == "" || len(raw) > 200 {
		writeJSON(w, http.StatusOK, inactive)
		return
	}
	row, err := s.q.GetOAuthTokenByHash(r.Context(), secret.Hash(raw))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeJSON(w, http.StatusOK, inactive)
			return
		}
		writeError(w, serverErr())
		return
	}
	now := s.now()
	if row.AppID != app.ID || row.TokenRevokedAt.Valid || row.GrantRevokedAt.Valid || row.UserDisabledAt.Valid ||
		!row.TokenExpiresAt.Time.After(now) || (row.Kind == "refresh" && row.TokenUsedAt.Valid) {
		writeJSON(w, http.StatusOK, inactive)
		return
	}
	scopes := intersect(intersect(row.TokenScopes, row.GrantScopes), s.appCap(app.Dynamic, row.Resource, app.Scopes))
	out := map[string]any{"active": true, "scope": strings.Join(scopes, " "), "client_id": app.ClientID, "username": row.Handle, "sub": row.UserID.String(),
		"token_type": map[string]string{"access": "Bearer", "refresh": "refresh_token"}[row.Kind], "exp": row.TokenExpiresAt.Time.Unix(), "iat": row.TokenCreatedAt.Time.Unix(), "iss": s.Issuer}
	aud := row.Resource
	if aud == "" {
		aud = s.APIResource()
	}
	out["aud"] = aud
	writeJSON(w, http.StatusOK, out)
}

// ---- registro dinámico de clientes (RFC 7591) ----

type registerRequest struct {
	RedirectURIs []string `json:"redirect_uris"`
	ClientName   string   `json:"client_name"`
	ClientURI    string   `json:"client_uri"`
	Scope        string   `json:"scope"`
	GrantTypes   []string `json:"grant_types"`
	ResponseType []string `json:"response_types"`
	AuthMethod   string   `json:"token_endpoint_auth_method"`
}

// HandleRegister es POST /oauth/register. Está cerrado salvo que la administración lo abra (DynamicRegistrationOpen). Está
// pensado para clientes MCP, que no pueden pedir que alguien los dé de alta antes: registra solo clientes públicos (protegidos por PKCE), con alcances de lectura, comentarios y propuestas, y sin dueño. Está limitado
// por IP y por total, y un cliente que nadie autoriza en 30 días se borra. Cada persona sigue decidiendo en la pantalla de
// consentimiento, donde el cliente se muestra como «no verificado».
func (s *Service) HandleRegister(w http.ResponseWriter, r *http.Request) {
	if !s.allow(w, r) {
		return
	}
	if !s.DynamicRegistrationOpen(r.Context()) {
		writeError(w, oerr(http.StatusForbidden, "access_denied", "El registro dinámico de clientes está cerrado en esta instalación. "+ // idioma: no
			"Da de alta el cliente a mano, con una cuenta, en "+s.Issuer+"/ajustes/desarrollador/aplicaciones (o en Organización → Automatizar → Aplicaciones) "+ // idioma: no
			"y pon ese client_id en la configuración de tu cliente. Quien administra la instalación puede abrir el registro en "+s.Issuer+"/admin.")) // idioma: no
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		writeError(w, oerr(http.StatusBadRequest, "invalid_client_metadata", "usa Content-Type: application/json"))
		return
	}
	var req registerRequest
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(&req); err != nil {
		writeError(w, oerr(http.StatusBadRequest, "invalid_client_metadata", "JSON ilegible"))
		return
	}
	ctx, ip := r.Context(), clientIP(r)
	meta := func(d string) *Error { return oerr(http.StatusBadRequest, "invalid_client_metadata", d) }
	if req.AuthMethod != "" && req.AuthMethod != "none" {
		writeError(w, meta("solo se registran clientes públicos: token_endpoint_auth_method=none")) // idioma: no
		return
	}
	for _, g := range req.GrantTypes {
		if g != GrantAuthorizationCode && g != GrantRefreshToken {
			writeError(w, meta("grant_types admitidos: authorization_code y refresh_token")) // idioma: no
			return
		}
	}
	for _, t := range req.ResponseType {
		if t != "code" {
			writeError(w, meta("response_types admitido: code"))
			return
		}
	}
	name := cleanText(req.ClientName)
	if n := utf8.RuneCountInString(name); n == 0 || n > 60 || hasControl(name) {
		writeError(w, meta("client_name es obligatorio (hasta 60 caracteres)")) // idioma: no
		return
	}
	if why := accounts.PlatformImitation(name); why != "" {
		writeError(w, meta("client_name "+why+": elige otro")) // idioma: no
		return
	}
	if len(req.RedirectURIs) == 0 || len(req.RedirectURIs) > 10 {
		writeError(w, oerr(http.StatusBadRequest, "invalid_redirect_uri", "indica entre 1 y 10 redirect_uris")) // idioma: no
		return
	}
	var uris []string
	for _, u := range req.RedirectURIs {
		if ValidateRedirectURI(u) != nil {
			writeError(w, oerr(http.StatusBadRequest, "invalid_redirect_uri", "redirect_uri no válida: usa https, http://127.0.0.1 o un esquema propio con forma de dominio, sin comodines")) // idioma: no
			return
		}
		uris = append(uris, u)
	}
	// Se piden alcances que no existen o que un cliente sin dueño no puede tener: se ignoran, y la respuesta dice cuáles quedaron.
	allowed := actionStrings(dynamicScopes)
	var scopes []string
	for _, sc := range strings.Fields(req.Scope) {
		if contains(allowed, sc) && !contains(scopes, sc) {
			scopes = append(scopes, sc)
		}
	}
	if len(scopes) == 0 {
		scopes = actionStrings(defaultScopes)
	}
	sort.Strings(scopes)
	homepage := strings.TrimSpace(req.ClientURI)
	if validWebURL(homepage) != nil {
		homepage = ""
	}
	var app store.OauthApp
	var refused *Error
	err := s.tx(ctx, func(q *store.Queries) error {
		// Un solo cerrojo para todos los registros: los dos topes se cuentan y se llenan sin nadie en medio.
		if err := q.LockOAuthQuota(ctx, "registro-dinamico"); err != nil {
			return err
		}
		if n, err := q.CountRecentDynamicOAuthApps(ctx, tope.OriginKey(ip)); err != nil {
			return err
		} else if int(n) >= s.DynamicPerHour {
			refused = oerr(http.StatusTooManyRequests, "slow_down", fmt.Sprintf("llegaste al máximo de %d registros de clientes por hora desde esta dirección; espera una hora", s.DynamicPerHour)) // idioma: no
			return nil
		}
		if err := q.PruneDynamicOAuthApps(ctx); err != nil {
			return err
		}
		if n, err := q.CountDynamicOAuthApps(ctx); err != nil {
			return err
		} else if int(n) >= s.DynamicMax {
			refused = oerr(http.StatusServiceUnavailable, "temporarily_unavailable", "el registro dinámico está lleno; inténtalo más tarde") // idioma: no
			return nil
		}
		var err error
		app, err = q.CreateOAuthApp(ctx, store.CreateOAuthAppParams{ClientID: newClientID(), Name: name, HomepageUrl: homepage, Dynamic: true, RegisteredIp: ip,
			RedirectUris: uris, Scopes: scopes})
		return err
	})
	if err != nil {
		writeError(w, serverErr())
		return
	}
	if refused != nil {
		if refused.Status == http.StatusTooManyRequests {
			w.Header().Set("Retry-After", "3600")
		}
		writeError(w, refused)
		return
	}
	s.au.Log(ctx, audit.Event{Action: audit.OAuthAppRegistered, ResourceKind: "oauth_app", ResourceID: app.ID.String(), IP: ip,
		Detail: map[string]any{"nombre": app.Name, "cliente": app.ClientID, "alcances": app.Scopes, "retornos": len(uris)}})
	writeJSON(w, http.StatusCreated, map[string]any{
		"client_id": app.ClientID, "client_id_issued_at": app.CreatedAt.Time.Unix(), "client_name": app.Name, "redirect_uris": app.RedirectUris,
		"grant_types": []string{GrantAuthorizationCode, GrantRefreshToken}, "response_types": []string{"code"}, "token_endpoint_auth_method": "none",
		"scope": strings.Join(app.Scopes, " "),
	})
}

// ---- metadatos ----

// bufWriter guarda la respuesta de otro manejador para poder completarla.
type bufWriter struct {
	h    http.Header
	code int
	buf  bytes.Buffer
}

func (b *bufWriter) Header() http.Header         { return b.h }
func (b *bufWriter) WriteHeader(c int)           { b.code = c }
func (b *bufWriter) Write(p []byte) (int, error) { return b.buf.Write(p) }

func union(a any, extra ...string) []string {
	var out []string
	seen := map[string]bool{}
	if l, ok := a.([]any); ok {
		for _, x := range l {
			if v, ok := x.(string); ok && !seen[v] {
				seen[v] = true
				out = append(out, v)
			}
		}
	}
	for _, v := range extra {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

// MergeMetadata completa el documento de GET /.well-known/oauth-authorization-server (RFC 8414) que ya publica el intercambio de
// tokens con lo de este servidor: endpoints, concesiones, PKCE, métodos de autenticación y alcances. Lo que el otro manejador
// publique (claves, DPoP, tipos de token) se conserva.
func (s *Service) MergeMetadata(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bw := &bufWriter{h: http.Header{}, code: http.StatusOK}
		next.ServeHTTP(bw, r)
		doc := map[string]any{}
		if bw.code != http.StatusOK || json.Unmarshal(bw.buf.Bytes(), &doc) != nil {
			for k, v := range bw.h {
				w.Header()[k] = v
			}
			w.WriteHeader(bw.code)
			_, _ = w.Write(bw.buf.Bytes())
			return
		}
		if _, ok := doc["issuer"]; !ok {
			doc["issuer"] = s.Issuer
		}
		if _, ok := doc["token_endpoint"]; !ok {
			doc["token_endpoint"] = s.Issuer + "/oauth/token"
		}
		doc["authorization_endpoint"] = s.Issuer + "/oauth/authorize"
		doc["revocation_endpoint"] = s.Issuer + "/oauth/revoke"
		doc["device_authorization_endpoint"] = s.Issuer + "/oauth/device_authorization"
		doc["introspection_endpoint"] = s.Issuer + "/oauth/introspect"
		if s.DynamicRegistrationOpen(r.Context()) {
			doc["registration_endpoint"] = s.Issuer + "/oauth/register"
		}
		doc["response_types_supported"] = []string{"code"}
		doc["response_modes_supported"] = []string{"query"}
		doc["grant_types_supported"] = union(doc["grant_types_supported"], GrantAuthorizationCode, GrantRefreshToken, GrantDeviceCode)
		doc["code_challenge_methods_supported"] = []string{"S256"}
		doc["token_endpoint_auth_methods_supported"] = union(doc["token_endpoint_auth_methods_supported"], "client_secret_basic", "client_secret_post", "none")
		doc["revocation_endpoint_auth_methods_supported"] = []string{"client_secret_basic", "client_secret_post", "none"}
		doc["introspection_endpoint_auth_methods_supported"] = []string{"client_secret_basic", "client_secret_post"}
		var scopes []string
		for _, a := range authz.TokenGrantable {
			scopes = append(scopes, string(a))
		}
		doc["scopes_supported"] = scopes
		doc["authorization_response_iss_parameter_supported"] = true
		for k, v := range bw.h {
			if k != "Content-Length" {
				w.Header()[k] = v
			}
		}
		writeJSONKeep(w, doc)
	})
}

// writeJSONKeep escribe un documento público respetando la caché que ya fijó quien lo armó.
func writeJSONKeep(w http.ResponseWriter, v any) {
	if w.Header().Get("Content-Type") == "" {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
	}
	if w.Header().Get("Cache-Control") == "" {
		w.Header().Set("Cache-Control", "public, max-age=300")
	}
	_ = json.NewEncoder(w).Encode(v)
}

// ResourceMetadataURL es donde se publican los metadatos del recurso protegido de la API (RFC 9728 §3.1).
func (s *Service) ResourceMetadataURL() string {
	return s.Issuer + "/.well-known/oauth-protected-resource/api/v1"
}

// MCPMetadataURL es lo mismo para el servidor MCP.
func (s *Service) MCPMetadataURL() string {
	return s.Issuer + "/.well-known/oauth-protected-resource/mcp"
}

// MCPScopes son los alcances que el recurso MCP anuncia. Lo demás que una persona puede dejarle a un cliente no se anuncia:
// se marca al autorizarlo (mcp_opcionales.go).
var MCPScopes = []authz.Action{authz.ProjectRead, authz.ProjectComment, authz.ProjectPropose, authz.ProjectLand, authz.OrgRead, authz.UserRead}

// HandleResourceMetadata es GET /.well-known/oauth-protected-resource[/api/v1|/mcp] (RFC 9728): dice a un cliente qué servidor
// de autorización usar para ese recurso y con qué alcances.
func (s *Service) HandleResourceMetadata(w http.ResponseWriter, r *http.Request) {
	resource, name, actions := s.APIResource(), "API de jighub", authz.TokenGrantable // idioma: no
	switch strings.TrimRight(strings.TrimPrefix(r.URL.Path, "/.well-known/oauth-protected-resource"), "/") {
	case "", "/api/v1":
	case "/mcp":
		resource, name, actions = s.MCPResource(), "Servidor MCP de jighub", MCPScopes // idioma: no
	default:
		http.NotFound(w, r)
		return
	}
	var scopes []string
	for _, a := range actions {
		scopes = append(scopes, string(a))
	}
	w.Header().Set("Cache-Control", "public, max-age=300")
	writeJSONKeep(w, map[string]any{
		"resource": resource, "authorization_servers": []string{s.Issuer}, "scopes_supported": scopes,
		"bearer_methods_supported": []string{"header"}, "resource_name": name, "resource_documentation": s.Issuer + "/api/",
	})
}

// WithResourceMetadata añade resource_metadata a los 401 de la API (RFC 9728 §5.1): así un cliente MCP que llega sin token descubre
// dónde autorizarse.
func (s *Service) WithResourceMetadata(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(&resourceWriter{ResponseWriter: w, url: s.ResourceMetadataURL()}, r)
	})
}

type resourceWriter struct {
	http.ResponseWriter
	url  string
	done bool
}

func (w *resourceWriter) WriteHeader(code int) {
	if !w.done {
		w.done = true
		if h := w.Header(); code == http.StatusUnauthorized {
			if v := h.Get("WWW-Authenticate"); strings.HasPrefix(v, "Bearer") && !strings.Contains(v, "resource_metadata") {
				h.Set("WWW-Authenticate", v+`, resource_metadata="`+w.url+`"`)
			}
		}
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *resourceWriter) Write(p []byte) (int, error) {
	if !w.done {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(p)
}

func (w *resourceWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap deja que http.ResponseController llegue a la conexión.
func (w *resourceWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
