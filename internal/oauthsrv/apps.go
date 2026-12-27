package oauthsrv

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/espacio"
	"jighub/internal/gallery"
	"jighub/internal/idioma"
	"jighub/internal/md"
	"jighub/internal/quota"
	"jighub/internal/secret"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
)

// Owner es el dueño de una aplicación: una persona o una organización (solo uno de los dos).
type Owner struct {
	UserID uuid.UUID
	OrgID  uuid.UUID
}

// AppInput son los datos que el dueño edita de una aplicación.
type AppInput struct {
	Name         string
	Description  string
	HomepageURL  string
	RedirectURIs []string
	Scopes       []string
	Confidential bool // solo al crear: una aplicación con servidor propio guarda un secreto; una de escritorio o móvil, no
}

// Los «no» de este archivo son un *accounts.Error con el mensaje en español, que la web enseña con Mensaje.
func bad(text idioma.Texto) error { return refuse(accounts.KindInvalid, text) }

func notFound() error { return refuse(accounts.KindNotFound, textos.CuentasOauthNoExiste) }

// oauthSpanish es el contexto con el que Error() escribe lo que lleva datos: siempre en español.
var oauthSpanish = idioma.Con(context.Background(), string(idioma.ES))

// detailed es el «no» que lleva datos: say lo escribe en el idioma de ctx.
type detailed struct {
	e   *accounts.Error
	say func(context.Context) string
}

func (d detailed) Error() string                      { return d.e.Msg }
func (d detailed) Unwrap() error                      { return d.e }
func (d detailed) Mensaje(ctx context.Context) string { return d.say(ctx) }

func badWith(say func(context.Context) string) error {
	return detailed{&accounts.Error{Kind: accounts.KindInvalid, Msg: say(oauthSpanish)}, say}
}

// badCause es el «no» que escribe otro paquete (es): se traduce cuando su error sabe hacerlo.
func badCause(es string, cause error) error {
	return badWith(func(ctx context.Context) string {
		if idioma.Actual(ctx) != idioma.ES {
			var withData interface{ Mensaje(context.Context) string }
			if errors.As(cause, &withData) {
				return withData.Mensaje(ctx)
			}
			var translated interface{ Texto() idioma.Texto }
			if errors.As(cause, &translated) {
				return translated.Texto().T(ctx)
			}
		}
		return es
	})
}

// Mensaje es idioma.Mensaje más los «no» que llevan datos: con él enseña la web los errores de este paquete.
func Mensaje(ctx context.Context, err error) string {
	var withData interface{ Mensaje(context.Context) string }
	if errors.As(err, &withData) {
		return withData.Mensaje(ctx)
	}
	return idioma.Mensaje(ctx, err)
}

// imitationReason traduce el porqué de accounts.PlatformImitation, que llega en español.
func imitationReason(ctx context.Context, why string) string {
	for _, t := range []idioma.Texto{textos.CuentasOauthImitaOculto, textos.CuentasOauthImitaMezcla, textos.CuentasOauthImitaReservado, textos.CuentasOauthImitaJighub} {
		if t.En(idioma.ES) == why {
			return t.T(ctx)
		}
	}
	return why
}

// authorizeOwner comprueba que quien pide puede gestionar las aplicaciones de ese dueño. Un token nunca crea ni cambia
// aplicaciones: se gestionan con la sesión de una persona.
func (s *Service) authorizeOwner(ctx context.Context, c accounts.Caller, o Owner) error {
	ok := false
	switch {
	case c.Actor.IsAnonymous() || c.Actor.Disabled || c.Actor.Token != nil || !c.Actor.IsHuman():
	case o.OrgID != uuid.Nil:
		ok = s.az.Can(ctx, c.Actor, authz.OrgSettings, authz.OrgRes(o.OrgID))
	default:
		ok = o.UserID == c.Actor.ID
	}
	if ok {
		return nil
	}
	var org *uuid.UUID
	if o.OrgID != uuid.Nil {
		org = &o.OrgID
	}
	s.au.Log(ctx, audit.Event{OrgID: org, Action: audit.AccessDenied, ResourceKind: "oauth_app", Result: audit.Denied, IP: c.IP,
		Detail: map[string]any{"acción": "oauth.app.manage"}}.By(c.Actor)) // idioma: no
	return refuse(accounts.KindForbidden, textos.CuentasOauthNoGestionas)
}

func ownerOf(a store.OauthApp) Owner {
	var o Owner
	if a.OwnerUserID != nil {
		o.UserID = *a.OwnerUserID
	}
	if a.OwnerOrgID != nil {
		o.OrgID = *a.OwnerOrgID
	}
	return o
}

// appFor carga una aplicación y comprueba que quien pide la gestiona. Quien no puede recibe «no existe».
func (s *Service) appFor(ctx context.Context, c accounts.Caller, id uuid.UUID) (store.OauthApp, error) {
	app, err := s.q.GetOAuthApp(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return app, notFound()
	}
	if err != nil { // no es que no exista: no se pudo leer
		slog.ErrorContext(ctx, "oauth: no se pudo leer una aplicación", "app", id, "error", err)
		return app, err
	}
	if app.Dynamic {
		return app, notFound() // sin dueño: nadie las edita
	}
	if err := s.authorizeOwner(ctx, c, ownerOf(app)); err != nil {
		return app, notFound()
	}
	return app, nil
}

func orgPtr(o Owner) *uuid.UUID {
	if o.OrgID == uuid.Nil {
		return nil
	}
	id := o.OrgID
	return &id
}

// ---- validación ----

func cleanText(s string) string { return strings.Join(strings.Fields(s), " ") }

func hasControl(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

// validate comprueba y normaliza lo que el dueño edita. Con dynamic, el alcance se limita al de los clientes dinámicos.
func validate(in AppInput, dynamic, official bool) (AppInput, error) {
	in.Name, in.Description, in.HomepageURL = cleanText(in.Name), strings.TrimSpace(in.Description), strings.TrimSpace(in.HomepageURL)
	if n := utf8.RuneCountInString(in.Name); n == 0 || n > 60 || hasControl(in.Name) {
		return in, bad(textos.CuentasOauthPonNombre)
	}
	// Las aplicaciones de quien administra la instalación sí pueden llevar la marca.
	if why := accounts.PlatformImitation(in.Name); why != "" && !official {
		name := in.Name
		return in, badWith(func(ctx context.Context) string {
			return textos.CuentasOauthNombreImita.T(ctx, name, imitationReason(ctx, why))
		})
	}
	if _, hidden := md.CopyableText(in.Description); hidden && !official {
		return in, bad(textos.CuentasOauthDescripcionRara)
	}
	if utf8.RuneCountInString(in.Description) > 280 || strings.ContainsAny(in.Description, "\x00\r") {
		return in, bad(textos.CuentasOauthDescripcionLarga)
	}
	if in.HomepageURL != "" {
		if err := validWebURL(in.HomepageURL); err != nil {
			return in, bad(textos.CuentasOauthPaginaHTTPS)
		}
	}
	if len(in.RedirectURIs) == 0 || len(in.RedirectURIs) > 10 {
		return in, bad(textos.CuentasOauthRetornosDeUnoADiez)
	}
	seen := map[string]bool{}
	var uris []string
	for _, u := range in.RedirectURIs {
		u = strings.TrimSpace(u)
		if u == "" || seen[u] {
			continue
		}
		if err := ValidateRedirectURI(u); err != nil {
			return in, err
		}
		seen[u] = true
		uris = append(uris, u)
	}
	if len(uris) == 0 {
		return in, bad(textos.CuentasOauthRetornoMinimo)
	}
	in.RedirectURIs = uris
	if len(in.Scopes) == 0 {
		return in, bad(textos.CuentasOauthEligePermiso)
	}
	allowed := actionStrings(authz.TokenGrantable)
	if dynamic {
		allowed = actionStrings(dynamicScopes)
	}
	seen = map[string]bool{}
	var scopes []string
	for _, sc := range in.Scopes {
		if !contains(allowed, sc) {
			return in, badWith(func(ctx context.Context) string { return textos.CuentasOauthPermisoNoPedible.T(ctx, sc) })
		}
		if !seen[sc] {
			seen[sc] = true
			scopes = append(scopes, sc)
		}
	}
	in.Scopes = scopes
	return in, nil
}

func validWebURL(raw string) error {
	if len(raw) > 200 {
		return errors.New("larga") // idioma: no
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.Fragment != "" || hasControl(raw) {
		return errors.New("no válida") // idioma: no
	}
	if u.Scheme == "https" || (u.Scheme == "http" && isLoopbackHost(u.Hostname())) {
		return nil
	}
	return errors.New("esquema") // idioma: no
}

func isLoopbackHost(h string) bool {
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// Esquemas que nunca pueden ser una dirección de retorno, aunque lleven punto.
var deniedSchemes = map[string]bool{"http": true, "https": true, "javascript": true, "data": true, "file": true, "vbscript": true, "about": true, "blob": true, "ftp": true, "ws": true, "wss": true}

// ValidateRedirectURI acepta direcciones https, http solo hacia el propio equipo (127.0.0.1, [::1], localhost: apps de escritorio, RFC 8252)
// y esquemas propios con la forma de un dominio al revés (`com.ejemplo.app:/retorno`). Nunca comodines ni fragmentos.
func ValidateRedirectURI(raw string) error {
	badURI := badWith(func(ctx context.Context) string { return textos.CuentasOauthRetornoInvalido.T(ctx, shortURI(raw)) })
	if len(raw) > 300 || hasControl(raw) || strings.ContainsAny(raw, "*") {
		return badURI
	}
	u, err := url.Parse(raw)
	if err != nil || u.Fragment != "" || u.User != nil || u.Scheme == "" {
		return badURI
	}
	switch u.Scheme {
	case "https":
		if u.Host == "" || u.Hostname() == "" {
			return badURI
		}
	case "http":
		if !isLoopbackHost(u.Hostname()) {
			return badURI
		}
	default:
		if deniedSchemes[u.Scheme] || !strings.Contains(u.Scheme, ".") {
			return badURI
		}
	}
	return nil
}

func shortURI(s string) string {
	if utf8.RuneCountInString(s) > 60 {
		return string([]rune(s)[:60]) + "…"
	}
	return s
}

// redirectMatches busca la dirección de retorno pedida entre las registradas. Es una comparación exacta; la única excepción es
// el puerto de una dirección http hacia el propio equipo (RFC 8252 §7.3): una app de escritorio abre el que le toque.
func redirectMatches(registered []string, given string) bool {
	for _, r := range registered {
		if r == given {
			return true
		}
	}
	g, err := url.Parse(given)
	if err != nil || g.Scheme != "http" || !isLoopbackHost(g.Hostname()) {
		return false
	}
	for _, r := range registered {
		u, err := url.Parse(r)
		if err != nil || u.Scheme != "http" || u.Hostname() != g.Hostname() {
			continue
		}
		if u.Path == g.Path && u.RawQuery == g.RawQuery {
			return true
		}
	}
	return false
}

// ---- CRUD ----

// clientID es el identificador público de una aplicación nueva.
func newClientID() string { return PrefixClient + strings.ToLower(secret.Random(24)) }

// CreateApp registra una aplicación. Si es confidencial devuelve su secreto de cliente: es la única vez que existe en claro.
func (s *Service) CreateApp(ctx context.Context, c accounts.Caller, owner Owner, in AppInput) (store.OauthApp, string, error) {
	if err := s.authorizeOwner(ctx, c, owner); err != nil {
		return store.OauthApp{}, "", err
	}
	in, err := validate(in, false, c.Actor.Admin && owner.UserID == c.Actor.ID)
	if err != nil {
		return store.OauthApp{}, "", err
	}
	p := store.CreateOAuthAppParams{ClientID: newClientID(), Name: in.Name, Description: in.Description, HomepageUrl: in.HomepageURL,
		OwnerOrgID: orgPtr(owner), Confidential: in.Confidential, RedirectUris: in.RedirectURIs, Scopes: in.Scopes, CreatedBy: &c.Actor.ID}
	if owner.OrgID == uuid.Nil {
		p.OwnerUserID = &owner.UserID
	}
	var raw string
	if in.Confidential {
		raw = secret.New(PrefixSecret, secretLen)
		p.SecretHash, p.SecretHint = secret.Hash(raw), raw[:len(PrefixSecret)+4]
	}
	var app store.OauthApp
	err = s.tx(ctx, func(q *store.Queries) error {
		payer := owner.UserID
		if owner.OrgID != uuid.Nil {
			payer = owner.OrgID
		}
		if err := q.LockOAuthQuota(ctx, "apps:"+payer.String()); err != nil {
			return err
		}
		var n int32
		var err error
		if owner.OrgID != uuid.Nil {
			n, err = q.CountOAuthAppsOfOrg(ctx, orgPtr(owner))
		} else {
			n, err = q.CountOAuthAppsOfUser(ctx, &owner.UserID)
		}
		if err != nil {
			return err
		}
		if n >= maxAppsOwner {
			return bad(textos.CuentasOauthDemasiadasApps)
		}
		if app, err = q.CreateOAuthApp(ctx, p); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: orgPtr(owner), Action: audit.OAuthAppCreated, ResourceKind: "oauth_app", ResourceID: app.ID.String(), IP: c.IP,
			Detail: map[string]any{"nombre": app.Name, "cliente": app.ClientID, "confidencial": app.Confidential, "alcances": app.Scopes}}.By(c.Actor)) // idioma: no
	})
	if err != nil {
		return store.OauthApp{}, "", err
	}
	return app, raw, nil
}

// UpdateApp cambia nombre, descripción, página, direcciones de retorno y permisos. Quitar un permiso lo quita también de lo que ya
// autorizaron las personas (los tokens valen la intersección con la aplicación).
func (s *Service) UpdateApp(ctx context.Context, c accounts.Caller, id uuid.UUID, in AppInput) (store.OauthApp, error) {
	app, err := s.appFor(ctx, c, id)
	if err != nil {
		return app, err
	}
	in, err = validate(in, false, c.Actor.Admin && ownerOf(app).UserID == c.Actor.ID)
	if err != nil {
		return app, err
	}
	err = s.tx(ctx, func(q *store.Queries) error {
		var err error
		if app, err = q.UpdateOAuthApp(ctx, store.UpdateOAuthAppParams{ID: id, Name: in.Name, Description: in.Description, HomepageUrl: in.HomepageURL,
			RedirectUris: in.RedirectURIs, Scopes: in.Scopes}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: app.OwnerOrgID, Action: audit.OAuthAppUpdated, ResourceKind: "oauth_app", ResourceID: app.ID.String(), IP: c.IP,
			Detail: map[string]any{"nombre": app.Name, "cliente": app.ClientID, "alcances": app.Scopes, "retornos": len(app.RedirectUris)}}.By(c.Actor)) // idioma: no
	})
	return app, err
}

// RotateSecret emite otro secreto de cliente y devuelve el nuevo, que no se vuelve a mostrar. El anterior sigue valiendo 24\n// horas; rotar otra vez lo anula ya.
func (s *Service) RotateSecret(ctx context.Context, c accounts.Caller, id uuid.UUID) (store.OauthApp, string, error) {
	app, err := s.appFor(ctx, c, id)
	if err != nil {
		return app, "", err
	}
	if !app.Confidential {
		return app, "", bad(textos.CuentasOauthPublicaSinSecreto)
	}
	raw := secret.New(PrefixSecret, secretLen)
	err = s.tx(ctx, func(q *store.Queries) error {
		if err := q.RotateOAuthAppSecret(ctx, store.RotateOAuthAppSecretParams{ID: id, SecretHash: secret.Hash(raw), SecretHint: raw[:len(PrefixSecret)+4]}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: app.OwnerOrgID, Action: audit.OAuthAppSecretRotated, ResourceKind: "oauth_app", ResourceID: app.ID.String(), IP: c.IP,
			Detail: map[string]any{"nombre": app.Name, "cliente": app.ClientID}}.By(c.Actor)) // idioma: no
	})
	if err != nil {
		return app, "", err
	}
	app, _ = s.q.GetOAuthApp(ctx, id)
	return app, raw, nil
}

// DeleteApp borra la aplicación y, con ella, todas sus autorizaciones y tokens.
func (s *Service) DeleteApp(ctx context.Context, c accounts.Caller, id uuid.UUID) error {
	app, err := s.appFor(ctx, c, id)
	if err != nil {
		return err
	}
	users, _ := s.q.CountOAuthAppUsers(ctx, id)
	return s.tx(ctx, func(q *store.Queries) error {
		if _, err := q.DeleteOAuthApp(ctx, id); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: app.OwnerOrgID, Action: audit.OAuthAppDeleted, ResourceKind: "oauth_app", ResourceID: app.ID.String(), IP: c.IP,
			Detail: map[string]any{"nombre": app.Name, "cliente": app.ClientID, "personas": users}}.By(c.Actor)) // idioma: no
	})
}

// SetLogo guarda el logo (JPEG, PNG, WebP o GIF de hasta 64 KB, recodificado a PNG); con data vacío lo quita. Se reconoce por su contenido, no por el nombre.
func (s *Service) SetLogo(ctx context.Context, c accounts.Caller, id uuid.UUID, data []byte) error {
	app, err := s.appFor(ctx, c, id)
	if err != nil {
		return err
	}
	typ := ""
	if len(data) > 0 {
		if authz.DiskFull() {
			return badCause(authz.DiskFullMessage, authz.ErrDiskFull)
		}
		out, err := gallery.PrepareLogo(ctx, data) // se sirve público: se guarda recodificado, sin lo que trajera dentro
		var upload gallery.UploadError
		var busy *tope.MemoryError
		switch {
		case errors.As(err, &upload):
			return badCause(upload.Error(), upload)
		case errors.As(err, &busy):
			return badCause(busy.UserMessage(), busy)
		case err != nil:
			return err
		}
		data, typ = out, gallery.LogoMIME
	} else {
		data = nil
	}
	write := func(ctx context.Context, q store.Querier) error {
		if err := q.SetOAuthAppLogo(ctx, store.SetOAuthAppLogoParams{ID: id, Logo: data, LogoType: typ}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{OrgID: app.OwnerOrgID, Action: audit.OAuthAppUpdated, ResourceKind: "oauth_app", ResourceID: app.ID.String(), IP: c.IP,
			Detail: map[string]any{"nombre": app.Name, "cliente": app.ClientID, "logo": typ != ""}}.By(c.Actor)) // idioma: no
	}
	return s.keepBytes(ctx, app, int64(len(data)-len(app.Logo)), textos.CuentasOauthSinEspacioLogo, write)
}

// Space es el tope de espacio por dueño (*espacio.Service).
type Space interface {
	Enforced() bool
	OwnerOf(ctx context.Context, org uuid.UUID) (espacio.Owner, error)
	Balance(ctx context.Context, o espacio.Owner, add int64, then func(context.Context, store.Querier) error) (espacio.State, error)
}

// keepBytes guarda una imagen de la aplicación; si crece, solo cuando al dueño le cabe (noRoom es el «no» si no cabe).
func (s *Service) keepBytes(ctx context.Context, app store.OauthApp, add int64, noRoom idioma.Texto, write func(ctx context.Context, q store.Querier) error) error {
	if s.Space == nil || !s.Space.Enforced() || add <= 0 {
		return s.txDir(ctx, func(ctx context.Context, q *store.Queries) error { return write(ctx, q) })
	}
	var owner espacio.Owner
	switch {
	case app.OwnerUserID != nil:
		owner = espacio.Person(*app.OwnerUserID)
	case app.OwnerOrgID != nil:
		var err error
		if owner, err = s.Space.OwnerOf(ctx, *app.OwnerOrgID); err != nil {
			return err
		}
	default:
		return bad(textos.CuentasOauthSinDueno)
	}
	_, err := s.Space.Balance(ctx, owner, add, write)
	var full *quota.Exceeded
	switch {
	case errors.As(err, &full) && full.Installation:
		return badWith(func(ctx context.Context) string { return textos.CuentasOauthLogoNoGuardado.T(ctx, Mensaje(ctx, full)) })
	case errors.As(err, &full):
		return bad(noRoom)
	case errors.Is(err, espacio.ErrUnmeasured):
		return badCause(espacio.ErrUnmeasured.Error(), espacio.ErrUnmeasured)
	}
	return err
}

// UsersUnknown es la cuenta de personas cuando no se pudo leer: un cero diría que borrarla no le quita el acceso a nadie.
const UsersUnknown int32 = -1

// appUsers cuenta las personas que tienen autorizada la aplicación; UsersUnknown si no se puede leer.
func (s *Service) appUsers(ctx context.Context, id uuid.UUID) int32 {
	n, err := s.q.CountOAuthAppUsers(ctx, id)
	if err != nil {
		slog.ErrorContext(ctx, "oauth: no se pudo contar quién usa una aplicación", "app", id, "error", err)
		return UsersUnknown
	}
	return n
}

// AppRow es una aplicación de la lista de su dueño.
type AppRow struct {
	App   store.OauthApp
	Users int32 // personas que la tienen autorizada, o UsersUnknown
}

// AppsOf lista las aplicaciones de un dueño.
func (s *Service) AppsOf(ctx context.Context, c accounts.Caller, owner Owner) ([]AppRow, error) {
	if err := s.authorizeOwner(ctx, c, owner); err != nil {
		return nil, err
	}
	var apps []store.OauthApp
	var err error
	if owner.OrgID != uuid.Nil {
		apps, err = s.q.ListOAuthAppsOfOrg(ctx, orgPtr(owner))
	} else {
		apps, err = s.q.ListOAuthAppsOfUser(ctx, &owner.UserID)
	}
	if err != nil {
		return nil, err
	}
	out := make([]AppRow, 0, len(apps))
	for _, a := range apps {
		out = append(out, AppRow{App: a, Users: s.appUsers(ctx, a.ID)})
	}
	return out, nil
}

// App devuelve una aplicación de la que quien pide es dueño (o dueño de su organización).
func (s *Service) App(ctx context.Context, c accounts.Caller, id uuid.UUID) (store.OauthApp, int32, error) {
	app, err := s.appFor(ctx, c, id)
	if err != nil {
		return app, 0, err
	}
	return app, s.appUsers(ctx, id), nil
}

// Logo devuelve el logo de una aplicación por su identificador de cliente; vacío si no tiene. Es público: se muestra en la
// pantalla de consentimiento de cualquiera.
func (s *Service) Logo(ctx context.Context, clientID string) ([]byte, string, bool) {
	app, err := s.q.GetOAuthAppAunqueRetirada(ctx, clientID)
	if err != nil || len(app.Logo) == 0 {
		return nil, "", false
	}
	if app.LogoClean {
		return app.Logo, app.LogoType, true
	}
	// Guardado tal cual llegó: se recodifica antes de servirlo la primera vez; lo que no se puede leer no se sirve.
	out, err := gallery.PrepareLogo(ctx, app.Logo)
	if err != nil {
		return nil, "", false
	}
	if err := s.q.CleanOAuthAppLogo(ctx, store.CleanOAuthAppLogoParams{ID: app.ID, Clean: out, LogoType: gallery.LogoMIME, Old: app.Logo}); err != nil {
		slog.WarnContext(ctx, "oauth: el logo recodificado no se pudo guardar", "aplicación", app.ID, "error", err) // idioma: no
	}
	return out, gallery.LogoMIME, true
}

// tx corre fn en una transacción: si fn falla, no queda nada.
func (s *Service) tx(ctx context.Context, fn func(q *store.Queries) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := fn(store.New(tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
