package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"net/http"
	"net/mail"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
)

// La puerta para gente nueva y para quien perdió el acceso (docs/CUENTAS-Y-PERMISOS.md, «Alta y recuperación»): un código
// al correo, un nombre de usuario y una passkey. jighub no tiene contraseñas. Ninguna respuesta dice si una dirección ya
// tiene cuenta: en los dos casos se guarda un código y sale un correo (o ninguno) después de contestar.

// Propósitos de un código por correo.
const (
	CodeSignup  = "alta"
	CodeRecover = "recuperar"
)

const (
	// CodeTTL es lo que vale un código; VerifiedTTL, lo que se tiene para terminar después de escribirlo.
	CodeTTL      = 10 * time.Minute
	VerifiedTTL  = 15 * time.Minute
	codeAttempts = 5
	// linkTTL es lo que vale el enlace del correo de recuperación: lo que dura el tope diario de la dirección, para que
	// quien lo gasta pidiendo códigos ajenos deje en el buzón con qué entrar (docs/PUERTA-TOPES.md).
	linkTTL = 24 * time.Hour
	// mailLinkPrefix distingue ese enlace de los de un solo uso que da quien administra (que no llevan puntos).
	mailLinkPrefix = "correo."
)

// Frenos. Van en la base: valen entre réplicas. Los de envío tienen tope por hora y por día, por IP, por red (/24 en IPv4;
// en IPv6 la IP ya es su /64 y la red, el /48) y por dirección de correo, y van por separado para altas y recuperaciones.
const (
	mailPerIP         = 4
	mailPerIPDay      = 6
	mailPerNet        = 8
	mailPerNetDay     = 12
	mailPerAddress    = 3
	mailPerAddressDay = 5
	// Recuperar es raro y su reserva es pequeña: menos al día, para que tres IP con cuentas propias no la gasten.
	recoverPerIPDay  = 3
	recoverPerNetDay = 6
	// recoverGuaranteed son los códigos de recuperación que una cuenta recibe al día aunque el techo esté gastado.
	recoverGuaranteed   = 2
	codesPerIP          = 30
	accountsPerIP       = 5
	accountsPerNet      = 10
	nameChecksPerSignup = 40
	nameChecksPerIP     = 120
)

// ErrThrottled, ErrNoMoreCodes y ErrDayFull viajan dentro de un *Throttled, que lleva el tope y cuándo volver: no tienen
// Texto() para que idioma.Mensaje no se quede solo con el principio. Se escriben con Mensaje.
var (
	ErrThrottled    = errors.New(textos.CuentasEntrarDemasiados.En(idioma.ES))
	ErrNoMoreCodes  = errors.New(textos.CuentasEntrarSinCodigos.En(idioma.ES))
	ErrPasskey      = idioma.NuevoError(textos.CuentasEntrarPasskeyNoVerificada)
	ErrBadEmail     = idioma.NuevoError(textos.CuentasEntrarCorreoMalo)
	ErrDisposable   = idioma.NuevoError(textos.CuentasEntrarCorreoDesechable)
	ErrBadCode      = idioma.NuevoError(textos.CuentasEntrarCodigoMalo)
	ErrCodeExpired  = idioma.NuevoError(textos.CuentasEntrarCodigoVencido)
	ErrNeedOwner    = idioma.NuevoError(textos.CuentasEntrarPrimeraCuenta)
	errStartAgain   = idioma.NuevoError(textos.CuentasEntrarAltaVencida)
	errRecoverAgain = idioma.NuevoError(textos.CuentasEntrarRecuperacionVencida)
	ErrLongName     = idioma.NuevoError(textos.CuentasEntrarNombreLargo(accounts.MaxDisplayName))
	// ErrFull no dice cuántas cuentas hay ni cuál es el tope.
	ErrFull = idioma.NuevoError(textos.CuentasEntrarLleno)
	// ErrDayFull es ErrFull por el tope de altas del día: viene en un *Throttled, que dice cuándo vuelve a haber sitio.
	ErrDayFull error = dayFull{}
)

type dayFull struct{}

func (dayFull) Error() string     { return textos.CuentasEntrarLlenoHoy.En(idioma.ES) }
func (dayFull) Is(err error) bool { return err == ErrFull }

// enEspanol es el contexto con el que Error() escribe lo que lleva datos: siempre en español.
var enEspanol = idioma.Con(context.Background(), string(idioma.ES))

// Mensaje es idioma.Mensaje más lo que lleva datos: los frenos y los «no» de este paquete que se escriben al momento. La web
// enseña con él los errores de auth.
func Mensaje(ctx context.Context, err error) string {
	var con interface{ Mensaje(context.Context) string }
	if errors.As(err, &con) {
		return con.Mensaje(ctx)
	}
	return idioma.Mensaje(ctx, err)
}

// cuentaError es un *accounts.Error (errors.As lo sigue encontrando) que además se escribe en el idioma de quien mira.
// Msg y Error() siguen en español.
type cuentaError struct {
	e   *accounts.Error
	msg func(context.Context) string
}

func cuentaConDatos(e accounts.Error, msg func(context.Context) string) error {
	e.Msg = msg(enEspanol)
	return cuentaError{&e, msg}
}

func (c cuentaError) Error() string                      { return c.e.Msg }
func (c cuentaError) Unwrap() error                      { return c.e }
func (c cuentaError) Mensaje(ctx context.Context) string { return c.msg(ctx) }

// cuentaTexto es el cuentaError sin datos: también lo traduce idioma.Mensaje.
type cuentaTexto struct {
	cuentaError
	texto idioma.Texto
}

func cuentaFija(e accounts.Error, texto idioma.Texto) error {
	e.Msg = texto.En(idioma.ES)
	return cuentaTexto{cuentaError{&e, texto.T}, texto}
}

// Texto es el mensaje en los dos idiomas.
func (c cuentaTexto) Texto() idioma.Texto { return c.texto }

//go:embed desechables.txt
var disposableList string

var disposable = func() map[string]bool {
	m := map[string]bool{}
	for _, d := range strings.Fields(disposableList) {
		m[d] = true
	}
	return m
}()

// Throttled es un freno alcanzado: Of dice cuál (ErrThrottled, ErrNoMoreCodes o ErrDayFull) y Wait, cuánto falta. Max, What y
// Window dicen qué tope es (Max 0: no se dice, como los topes de la instalación).
type Throttled struct {
	Of     error
	Wait   time.Duration
	Max    int32
	What   idioma.Texto
	Window time.Duration
}

func (t *Throttled) Error() string { return t.Mensaje(enEspanol) }

// Mensaje es el freno en el idioma de ctx.
func (t *Throttled) Mensaje(ctx context.Context) string {
	var of string
	switch t.Of {
	case ErrThrottled:
		of = textos.CuentasEntrarDemasiados.T(ctx)
	case ErrNoMoreCodes:
		of = textos.CuentasEntrarSinCodigos.T(ctx)
	case ErrDayFull:
		of = textos.CuentasEntrarLlenoHoy.T(ctx)
	default:
		of = idioma.Mensaje(ctx, t.Of)
	}
	limit := ""
	if t.Max > 0 {
		limit = " (" + t.limit(ctx) + ")"
	}
	return textos.CuentasEntrarFreno.T(ctx, of, limit, within(ctx, t.Wait))
}

// limit es el tope escrito: «el máximo es 5 cuentas nuevas desde tu conexión por hora».
func (t *Throttled) limit(ctx context.Context) string {
	return textos.CuentasEntrarTope.T(ctx, t.Max, t.What.T(ctx), every(ctx, t.Window))
}

// every es tope.Every en el idioma de ctx.
func every(ctx context.Context, d time.Duration) string {
	switch {
	case d == time.Minute:
		return textos.CuentasEntrarPorMinuto.T(ctx)
	case d == time.Hour:
		return textos.CuentasEntrarPorHora.T(ctx)
	case d%time.Hour == 0:
		return textos.CuentasEntrarCadaHoras.T(ctx, int(d/time.Hour))
	}
	return textos.CuentasEntrarCadaMin.T(ctx, int(d/time.Minute))
}

func (t *Throttled) Unwrap() error          { return t.Of }
func (t *Throttled) RetryIn() time.Duration { return t.Wait }

func within(ctx context.Context, d time.Duration) string {
	switch m := int((d + time.Minute - 1) / time.Minute); {
	case m <= 1:
		return textos.CuentasEntrarEnUnMinuto.T(ctx)
	case m <= 90:
		return textos.CuentasEntrarEnMinutos.T(ctx, m)
	default:
		return textos.CuentasEntrarEnHoras.T(ctx, (m+59)/60)
	}
}

// DoorReason es el código corto de por qué se rechazó un paso de la puerta, para el registro del servidor: nunca lleva lo
// escrito ni el correo. Vacío: no es culpa de lo pedido, es un fallo nuestro.
func DoorReason(err error) string {
	for _, k := range []struct {
		err    error
		reason string
	}{
		{ErrNoMoreCodes, "sin-cupo"}, {ErrThrottled, "frecuencia"}, {ErrBadEmail, "correo-invalido"}, {ErrDisposable, "correo-desechable"}, {ErrDomainNotAllowed, "dominio"},
		{ErrBadCode, "codigo"}, {ErrCodeExpired, "vencido"}, {errStartAgain, "vencido"}, {errRecoverAgain, "vencido"},
		{ErrNeedOwner, "sin-dueno"}, {ErrLongName, "nombre-largo"}, {ErrDayFull, "lleno-hoy"}, {ErrFull, "lleno"}, {ErrInviteClosed, "cerrado"}, {ErrNeedProvenEmail, "sin-correo"}, {ErrHandleUnavailable, accounts.HandleTaken}, {ErrPasskey, "passkey"}, {ErrAccountDisabled, "desactivada"},
	} {
		if errors.Is(err, k.err) {
			return k.reason
		}
	}
	return accounts.HandleReason(err)
}

// PasskeyDetail es la clase de fallo que da la biblioteca de WebAuthn (sin datos de la persona).
func PasskeyDetail(err error) string {
	var e *protocol.Error
	if errors.As(err, &e) {
		return e.Type
	}
	return ""
}

// NormalizeEmail valida una dirección escrita a mano y la deja en minúsculas.
func NormalizeEmail(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	a, err := mail.ParseAddress(raw)
	if err != nil || a.Address != raw || len(raw) > 254 {
		return "", ErrBadEmail
	}
	_, domain, _ := strings.Cut(raw, "@")
	if !strings.Contains(domain, ".") || strings.HasSuffix(domain, ".") {
		return "", ErrBadEmail
	}
	return strings.ToLower(raw), nil
}

// DisposableEmail dice si el dominio (o uno por encima) es de correo de usar y tirar: la lista embebida más extra.
func DisposableEmail(email string, extra []string) bool {
	_, domain, _ := strings.Cut(email, "@")
	for domain != "" && strings.Contains(domain, ".") {
		if disposable[domain] {
			return true
		}
		for _, e := range extra {
			if strings.EqualFold(e, domain) {
				return true
			}
		}
		_, domain, _ = strings.Cut(domain, ".")
	}
	return false
}

// throttleNet es la clave con la que se frena la red de una IP (NetPrefix). Lo que no es una dirección queda igual.
func throttleNet(ip string) string {
	if net := NetPrefix(ip); net != "" {
		return net
	}
	return ip
}

// throttleAddress resume la dirección sin su etiqueta «+algo» (y en Gmail sin puntos, que no cuentan): el freno no se salta
// con ana+1, ana+2 ni con a.n.a.
func throttleAddress(email string) string {
	local, domain, _ := strings.Cut(email, "@")
	local, _, _ = strings.Cut(local, "+")
	if domain == "gmail.com" || domain == "googlemail.com" {
		local, domain = strings.ReplaceAll(local, ".", ""), "gmail.com"
	}
	return exactAddress(local + "@" + domain)
}

// exactAddress resume la dirección tal cual. Es la que cuenta al recuperar: la cuenta se busca por la exacta, así que
// pedir para una variante sin cuenta no puede gastar los envíos de la que sí la tiene. A un buzón no le llegan más por eso:
// solo se envía a direcciones que alguien demostró.
func exactAddress(email string) string {
	sum := sha256.Sum256([]byte(email))
	return hex.EncodeToString(sum[:16])
}

// throttle cuenta una petición contra el freno key; what dice qué se cuenta, para quien lo pasa.
func (s *Service) throttle(ctx context.Context, key string, what idioma.Texto, max int32) error {
	return s.throttleIn(ctx, key, what, time.Hour, max)
}

func (s *Service) throttleIn(ctx context.Context, key string, what idioma.Texto, window time.Duration, max int32) error {
	row, err := s.q.HitThrottle(ctx, store.HitThrottleParams{Key: key, WindowSeconds: window.Seconds()})
	if err != nil {
		return err
	}
	if row.Hits > max {
		return &Throttled{Of: ErrThrottled, Wait: row.WindowStart.Time.Add(window).Sub(s.now()), Max: max, What: what, Window: window}
	}
	return nil
}

type accountLimit struct {
	key  string
	what idioma.Texto
	max  int32
}

// accountLimits son los frenos de altas de una IP, por hora: los de su conexión y los de su red.
func accountLimits(ip string) []accountLimit {
	return []accountLimit{
		{"alta-ip:" + tope.OriginKey(ip), textos.CuentasEntrarTopeAltasConexion, accountsPerIP},
		{"alta-red:" + throttleNet(ip), textos.CuentasEntrarTopeAltasRed, accountsPerNet},
	}
}

// AllowNewAccount cuenta un alta desde esa IP y la frena si ya van demasiadas, de ella o de su red, en la última hora.
func (s *Service) AllowNewAccount(ctx context.Context, ip string) error {
	for _, l := range accountLimits(ip) {
		if err := s.throttle(ctx, l.key, l.what, l.max); err != nil {
			return err
		}
	}
	return nil
}

// newAccountFits es AllowNewAccount sin contar nada: se mira antes de que el navegador cree la passkey en su aparato.
func (s *Service) newAccountFits(ctx context.Context, ip string) error {
	for _, l := range accountLimits(ip) {
		row, err := s.q.PeekThrottle(ctx, store.PeekThrottleParams{Key: l.key, WindowSeconds: time.Hour.Seconds()})
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if row.Hits >= l.max {
			return &Throttled{Of: ErrThrottled, Wait: row.WindowStart.Time.Add(time.Hour).Sub(s.now()), Max: l.max, What: l.what, Window: time.Hour}
		}
	}
	return nil
}

// roomFor es el tope total de cuentas (MaxAccounts) y el de altas por día (SignupsPerDay) para quien se da de alta por su
// cuenta; a quien invita la administración de la instalación no lo frenan. Dentro de inTx su candado hace que dos altas a la
// vez no pasen las dos por el último hueco.
func (s *Service) roomFor(ctx context.Context, q store.Querier, invitedBy *uuid.UUID) error {
	if authz.DiskFull() { // tampoco las invitadas
		return ErrFull
	}
	if s.MaxAccounts <= 0 && s.SignupsPerDay <= 0 {
		return nil
	}
	if admin, err := s.fromAdmin(ctx, q, invitedBy); err != nil || admin {
		return err
	}
	if err := q.LockAccountCreation(ctx); err != nil {
		return err
	}
	if s.MaxAccounts > 0 {
		n, err := q.CountPeople(ctx)
		if err != nil {
			return err
		}
		if n >= int64(s.MaxAccounts) {
			return ErrFull
		}
	}
	if s.SignupsPerDay <= 0 {
		return nil
	}
	const day = 24 * time.Hour
	at, err := q.SignupSlotTakenAt(ctx, store.SignupSlotTakenAtParams{Since: ts(s.now().Add(-day)), Pos: int32(s.SignupsPerDay - 1)})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return &Throttled{Of: ErrDayFull, Wait: at.Time.Add(day).Sub(s.now())}
}

// Full dice si el alta por cuenta propia ya llegó al tope: la pantalla lo cuenta antes de pedir nada.
func (s *Service) Full(ctx context.Context) (bool, error) {
	err := s.roomFor(ctx, s.q, nil)
	if errors.Is(err, ErrFull) {
		return true, nil
	}
	return false, err
}

// Mail es un correo por enviar.
type Mail struct {
	To, Subject, Body string
	// First: es de los primeros códigos del día de la dirección, y puede usar lo último del cupo de correo.
	First bool
	// Silent: no hay a quién escribir (recuperar una dirección sin cuenta). No se envía, pero gasta cupo como si saliera:
	// lo que quede del cupo no dice si la dirección tiene cuenta.
	Silent bool
}

// EmailRequest es lo que se pide al escribir la dirección.
type EmailRequest struct {
	Purpose, Email, IP string
	BaseURL            string
	BlockedDomains     []string // además de la lista embebida (solo para altas)
	// Tight, si no es nil, queda en true al recuperar con el techo de la instalación gastado. No depende de la dirección.
	Tight *bool
}

// StartEmailCode deja un código para la dirección y devuelve el correo que hay que mandar (nil: ninguno; Silent: solo se
// gasta su cupo). Lo que tarda, lo que gasta y si devuelve nil no dependen de que la dirección tenga cuenta: quien llama
// contesta igual y envía después.
func (s *Service) StartEmailCode(ctx context.Context, r EmailRequest) (uuid.UUID, *Mail, error) {
	email, err := NormalizeEmail(r.Email)
	if err != nil {
		return uuid.Nil, nil, err
	}
	if r.Purpose == CodeSignup {
		rules, err := accounts.ReadSignupRules(ctx, s.q)
		if err != nil {
			return uuid.Nil, nil, err
		}
		if DisposableEmail(email, slices.Concat(r.BlockedDomains, rules.Blocked)) {
			return uuid.Nil, nil, ErrDisposable
		}
	}
	if r.Purpose == CodeSignup { // antes de mirar la dirección: la respuesta es la misma para todas
		if err := s.roomFor(ctx, s.q, nil); err != nil {
			return uuid.Nil, nil, err
		}
	}
	// Los topes son iguales para toda dirección y toda conexión: ninguno depende de lo que jighub sepa de la cuenta.
	who := throttleAddress(email)
	if r.Purpose == CodeRecover {
		who = exactAddress(email)
	}
	if err := s.throttleMail(ctx, r.Purpose, r.IP, who); err != nil {
		return uuid.Nil, nil, err
	}
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return uuid.Nil, nil, err
	}
	id, code := uuid.New(), fmt.Sprintf("%06d", n.Int64())
	sum := codeHash(id, code)

	used, err := s.q.EmailInUse(ctx, email)
	if err != nil {
		return uuid.Nil, nil, err
	}
	accounts, err := s.q.ListAccountsByProvenEmail(ctx, email)
	if err != nil {
		return uuid.Nil, nil, err
	}
	base := strings.TrimRight(r.BaseURL, "/")
	host := base
	if u, err := url.Parse(base); err == nil {
		host = u.Host
	}
	// El correo va en el idioma que la cuenta eligió; si no hay cuenta o no eligió, en el de quien lo pide.
	mctx := ctx
	if len(accounts) > 0 && accounts[0].Language != "" {
		mctx = idioma.Con(ctx, accounts[0].Language)
	}
	ignore := textos.CuentasEntrarCorreoNoPediste.T(mctx)
	var msg *Mail
	switch {
	case r.Purpose == CodeSignup && used:
		msg = &Mail{Subject: textos.CuentasEntrarCorreoYaTienesAsunto.T(mctx, host), Body: textos.CuentasEntrarCorreoYaTienes.T(mctx, base, base)}
		sum = randomHash() // ningún código vale
	case r.Purpose == CodeSignup:
		msg = &Mail{Subject: textos.CuentasEntrarCorreoAltaAsunto.T(mctx, host), Body: textos.CuentasEntrarCorreoCodigo.T(mctx, code, ignore)}
	case len(accounts) > 0:
		msg = &Mail{Subject: textos.CuentasEntrarCorreoRecuperaAsunto.T(mctx, host), Body: textos.CuentasEntrarCorreoCodigo.T(mctx, code, ignore)}
	default:
		sum = randomHash()
		msg = &Mail{Silent: true}
	}
	if msg != nil && !msg.Silent {
		msg.To = email
	}
	// Al recuperar, los primeros códigos del día de cada dirección salen aunque el techo esté gastado: quien lo gasta pidiendo
	// para sus cuentas no deja sin entrar a las demás. Se cuenta tenga cuenta o no, igual que el techo: así ni el tiempo ni
	// el aviso de «quedan pocos envíos» dicen si la dirección la tiene.
	first := false
	if r.Purpose == CodeRecover {
		err := s.throttleIn(ctx, "envio:"+CodeRecover+":primero:"+who, textos.CuentasEntrarTopeCodigosDireccion, 24*time.Hour, recoverGuaranteed)
		var full *Throttled
		if err != nil && !errors.As(err, &full) {
			return uuid.Nil, nil, err
		}
		first = err == nil
	}
	if s.CodesPerDay > 0 {
		key, limit := s.codeCeiling(r.Purpose)
		err := s.throttleIn(ctx, key, textos.CuentasEntrarTopeCodigosTodos, 24*time.Hour, limit)
		var full *Throttled
		switch {
		case err == nil:
		case !errors.As(err, &full):
			return uuid.Nil, nil, err
		case r.Purpose == CodeSignup: // toda alta manda un correo: decirlo no dice nada de la dirección
			full.Of, full.Max = ErrNoMoreCodes, 0 // el techo de la instalación no se dice
			return uuid.Nil, nil, full
		default:
			if r.Tight != nil {
				*r.Tight = true
			}
			if !first {
				if !msg.Silent {
					slog.WarnContext(ctx, "correo: el techo diario de recuperaciones está gastado; no se envía el código")
				}
				msg, sum = nil, randomHash()
			}
		}
	}
	if msg != nil {
		msg.First = first
	}
	// Los códigos anteriores siguen vivos (quien pide otro puede no ser quien pidió el primero). No se acumulan sin tope: cada
	// uno vence solo y throttleMail limita cuántos se piden por dirección.
	if err := s.q.CreateEmailCode(ctx, store.CreateEmailCodeParams{ID: id, Purpose: r.Purpose, Email: email, CodeHash: sum, ExpiresAt: ts(s.now().Add(CodeTTL))}); err != nil {
		return uuid.Nil, nil, err
	}
	if r.Purpose == CodeRecover {
		if err := s.addMailLink(mctx, email, base, msg); err != nil {
			return uuid.Nil, nil, err
		}
	}
	return id, msg, nil
}

// linkSecrets es el tamaño del secreto del enlace: 39 cifras al azar, algo más de 128 bits (cifras porque
// CheckEmailCode solo conserva cifras). En la base queda su huella, de la que no se saca.
var linkSecrets = new(big.Int).Exp(big.NewInt(10), big.NewInt(39), nil)

// addMailLink deja una segunda fila y pone en el correo el enlace que la gasta. Sirve desde cualquier navegador, así que no hace falta pedir otro código para entrar. La fila se guarda
// también sin correo que enviar: el trabajo es el mismo.
func (s *Service) addMailLink(ctx context.Context, email, base string, msg *Mail) error {
	n, err := rand.Int(rand.Reader, linkSecrets)
	if err != nil {
		return err
	}
	id, code := uuid.New(), fmt.Sprintf("%039d", n)
	sum, send := codeHash(id, code), msg != nil && !msg.Silent
	if !send {
		sum = randomHash()
	}
	if err := s.q.CreateEmailCode(ctx, store.CreateEmailCodeParams{ID: id, Purpose: CodeRecover, Email: email, CodeHash: sum, ExpiresAt: ts(s.now().Add(linkTTL))}); err != nil {
		return err
	}
	if send {
		msg.Body += textos.CuentasEntrarCorreoEnlace.T(ctx, base+"/recuperar?t="+mailLinkPrefix+id.String()+"."+code)
	}
	return nil
}

// IsMailLink dice si el token de /recuperar es el enlace de un correo de recuperación.
func IsMailLink(token string) bool { return strings.HasPrefix(token, mailLinkPrefix) }

// UseMailLink gasta ese enlace: la dirección queda demostrada, igual que al escribir el código.
func (s *Service) UseMailLink(ctx context.Context, token, ip string) (uuid.UUID, error) {
	raw, code, _ := strings.Cut(strings.TrimPrefix(token, mailLinkPrefix), ".")
	id, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil, ErrCodeExpired
	}
	return id, s.CheckEmailCode(ctx, id, CodeRecover, code, ip)
}

// MailLinkAccounts son los usuarios que se pueden recuperar con ese enlace, para que la pantalla diga de quién es antes
// de gastarlo. No gasta nada; con un enlace que no sirve no devuelve ninguno.
func (s *Service) MailLinkAccounts(ctx context.Context, token string) ([]string, error) {
	raw, code, _ := strings.Cut(strings.TrimPrefix(token, mailLinkPrefix), ".")
	id, err := uuid.Parse(raw)
	if err != nil {
		return nil, nil
	}
	row, err := s.q.GetEmailCode(ctx, store.GetEmailCodeParams{ID: id, Purpose: CodeRecover})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil || row.VerifiedAt.Valid || subtle.ConstantTimeCompare(row.CodeHash, codeHash(id, code)) != 1 {
		return nil, err
	}
	users, err := s.q.ListAccountsByProvenEmail(ctx, row.Email)
	handles := make([]string, len(users))
	for i, u := range users {
		handles[i] = "@" + u.Handle
	}
	return handles, err
}

// codeCeiling es el techo diario de la instalación para un propósito: una cuarta parte queda para recuperar, de modo que
// quien agota las altas no deja sin recuperar a nadie, ni al revés.
func (s *Service) codeCeiling(purpose string) (key string, limit int32) {
	reserve := max(s.CodesPerDay/4, 1)
	if purpose == CodeRecover {
		return "envio:" + CodeRecover + ":total", int32(reserve)
	}
	return "envio:" + CodeSignup + ":total", int32(max(s.CodesPerDay-reserve, 1))
}

// throttleMail cuenta una petición de código contra los frenos de quien la hace y de la dirección pedida. Van en orden y se
// paran en el primero lleno: una IP frenada no gasta el de la red ni el de la dirección de otra persona.
func (s *Service) throttleMail(ctx context.Context, purpose, ip, address string) error {
	own, net := tope.OriginKey(ip), throttleNet(ip)
	day := 24 * time.Hour
	k := "envio:" + purpose + ":"
	perIPDay, perNetDay := int32(mailPerIPDay), int32(mailPerNetDay)
	if purpose == CodeRecover {
		perIPDay, perNetDay = recoverPerIPDay, recoverPerNetDay
	}
	mine, ours, theirs := textos.CuentasEntrarTopeCodigosConexion, textos.CuentasEntrarTopeCodigosRed, textos.CuentasEntrarTopeCodigosDireccion
	for _, l := range []struct {
		key    string
		what   idioma.Texto
		window time.Duration
		max    int32
	}{
		{k + "ip:" + own, mine, time.Hour, mailPerIP},
		{k + "ip-dia:" + own, mine, day, perIPDay},
		{k + "red:" + net, ours, time.Hour, mailPerNet},
		{k + "red-dia:" + net, ours, day, perNetDay},
		{k + "correo:" + address, theirs, time.Hour, mailPerAddress},
		{k + "correo-dia:" + address, theirs, day, mailPerAddressDay},
	} {
		if err := s.throttleIn(ctx, l.key, l.what, l.window, l.max); err != nil {
			return err
		}
	}
	return nil
}

func codeHash(id uuid.UUID, code string) []byte {
	h := sha256.Sum256(append(id[:], code...))
	return h[:]
}

func randomHash() []byte {
	b := make([]byte, sha256.Size)
	if _, err := rand.Read(b); err != nil {
		panic("sin aleatoriedad del sistema: " + err.Error())
	}
	return b
}

// PendingEmail es la dirección a la que se mandó el código y si ya se escribió.
func (s *Service) PendingEmail(ctx context.Context, id uuid.UUID, purpose string) (email string, verified bool, err error) {
	row, err := s.q.GetEmailCode(ctx, store.GetEmailCodeParams{ID: id, Purpose: purpose})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, ErrCodeExpired
	}
	return row.Email, row.VerifiedAt.Valid, err
}

// CheckEmailCode compara el código. Cada comparación gasta un intento; al acertar, la dirección queda demostrada.
func (s *Service) CheckEmailCode(ctx context.Context, id uuid.UUID, purpose, code, ip string) error {
	if err := s.throttle(ctx, "codigo-ip:"+tope.OriginKey(ip), textos.CuentasEntrarTopeComprobados, codesPerIP); err != nil {
		return err
	}
	row, err := s.q.AttemptEmailCode(ctx, store.AttemptEmailCodeParams{ID: id, Purpose: purpose, MaxAttempts: codeAttempts})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrCodeExpired
	}
	if err != nil {
		return err
	}
	code = strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, code)
	if subtle.ConstantTimeCompare(row.CodeHash, codeHash(id, code)) != 1 {
		if row.Attempts >= codeAttempts {
			return ErrCodeExpired
		}
		return ErrBadCode
	}
	n, err := s.q.VerifyEmailCode(ctx, store.VerifyEmailCodeParams{ID: id, ExpiresAt: ts(s.now().Add(VerifiedTTL))})
	if err == nil && n == 0 {
		return ErrCodeExpired
	}
	return err
}

// ---- alta con correo ----

// HandleCheck es lo que se contesta mientras alguien escribe su usuario.
type HandleCheck struct {
	Name       string // como quedará, ya corregido
	Reason     string // vacío: está libre
	Suggestion string // un nombre libre, si el pedido no vale
}

// CheckHandle comprueba un nombre antes de enviarlo. Solo contesta con un alta en curso (correo ya confirmado) y con tope por
// alta y por IP, para que no sirva para recorrer qué nombres existen.
func (s *Service) CheckHandle(ctx context.Context, code uuid.UUID, raw, ip string) (HandleCheck, error) {
	email, verified, err := s.PendingEmail(ctx, code, CodeSignup)
	if err != nil || !verified {
		return HandleCheck{}, errStartAgain
	}
	if err := s.throttle(ctx, "nombre-alta:"+code.String(), textos.CuentasEntrarTopeNombresAlta, nameChecksPerSignup); err != nil {
		return HandleCheck{}, err
	}
	if err := s.throttle(ctx, "nombre-ip:"+tope.OriginKey(ip), textos.CuentasEntrarTopeNombresConexion, nameChecksPerIP); err != nil {
		return HandleCheck{}, err
	}
	out := HandleCheck{Name: accounts.NormalizeHandle(raw)}
	err = accounts.CheckNewHandle(ctx, s.q, out.Name)
	if out.Reason = accounts.HandleReason(err); out.Reason == "" {
		return out, err
	}
	local, _, _ := strings.Cut(email, "@")
	out.Suggestion, err = accounts.SuggestHandle(ctx, s.q, out.Reason, out.Name, local)
	return out, err
}

type emailAccountData struct {
	registroData
	Code uuid.UUID `json:"code"`
}

// BeginEmailAccount empieza la passkey de quien ya demostró su dirección y elige su nombre de usuario.
func (s *Service) BeginEmailAccount(ctx context.Context, code uuid.UUID, handle, displayName, ip string) (uuid.UUID, *protocol.CredentialCreation, error) {
	proven, verified, err := s.PendingEmail(ctx, code, CodeSignup)
	if err != nil || !verified {
		return uuid.Nil, nil, errStartAgain
	}
	if s.policyNow(ctx, s.q, SignupOpen) != SignupOpen { // la administración cerró las altas por cuenta propia
		return uuid.Nil, nil, ErrSignupClosed
	}
	if err := s.admitted(ctx, s.q, proven, true); err != nil { // antes de crear la passkey en su aparato
		return uuid.Nil, nil, err
	}
	if open, err := s.SetupOpen(ctx); err != nil || open {
		return uuid.Nil, nil, errors.Join(err, ErrNeedOwner)
	}
	if err := s.roomFor(ctx, s.q, nil); err != nil {
		return uuid.Nil, nil, err
	}
	if err := s.newAccountFits(ctx, ip); err != nil {
		return uuid.Nil, nil, err
	}
	handle = accounts.NormalizeHandle(handle)
	if err := accounts.CheckNewHandle(ctx, s.q, handle); err != nil {
		return uuid.Nil, nil, err
	}
	if displayName = strings.TrimSpace(displayName); displayName == "" {
		displayName = handle
	} else if utf8.RuneCountInString(displayName) > accounts.MaxDisplayName {
		return uuid.Nil, nil, ErrLongName
	}
	if err := accounts.CheckAccountName(ctx, s.q, displayName, handle); err != nil {
		return uuid.Nil, nil, err
	}
	pending := store.User{ID: uuid.New(), Handle: handle, DisplayName: displayName}
	creation, session, err := s.newPasskeyOptions(waUser{u: pending})
	if err != nil {
		return uuid.Nil, nil, err
	}
	data, _ := json.Marshal(emailAccountData{registroData{Handle: handle, DisplayName: displayName, UserID: pending.ID, Session: *session}, code})
	id, err := s.q.CreateCeremony(ctx, store.CreateCeremonyParams{Kind: "registro-correo", Data: data, ExpiresAt: ts(s.now().Add(ceremonyTTL))})
	return id, creation, err
}

func (s *Service) newPasskeyOptions(u waUser, extra ...webauthn.RegistrationOption) (*protocol.CredentialCreation, *webauthn.SessionData, error) {
	return s.wa.BeginRegistration(u, append([]webauthn.RegistrationOption{
		webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementRequired),
		webauthn.WithAuthenticatorSelection(protocol.AuthenticatorSelection{ResidentKey: protocol.ResidentKeyRequirementRequired, UserVerification: protocol.VerificationRequired}),
	}, extra...)...)
}

// FinishEmailAccount valida la passkey, gasta el código, crea la cuenta y abre sesión.
func (s *Service) FinishEmailAccount(ctx context.Context, ceremony uuid.UUID, r *http.Request, c Client, onCreate func(context.Context, *store.Queries, store.User) error) (store.User, string, error) {
	row, err := s.q.TakeCeremony(ctx, store.TakeCeremonyParams{ID: ceremony, Kind: "registro-correo"})
	if err != nil {
		return store.User{}, "", errStartAgain
	}
	var d emailAccountData
	if err := json.Unmarshal(row.Data, &d); err != nil {
		return store.User{}, "", err
	}
	cred, err := s.wa.FinishRegistration(waUser{u: store.User{ID: d.UserID, Handle: d.Handle, DisplayName: d.DisplayName}}, d.Session, r)
	if err != nil {
		return store.User{}, "", fmt.Errorf("%w: %w", ErrPasskey, err)
	}
	if err := s.AllowNewAccount(ctx, c.IP); err != nil {
		return store.User{}, "", err
	}
	credJSON, _ := json.Marshal(cred)
	var user store.User
	err = s.inTx(ctx, func(q *store.Queries) error {
		if n, err := q.CountUsers(ctx); err != nil || n == 0 {
			return errors.Join(err, ErrNeedOwner)
		}
		if err := s.roomFor(ctx, q, nil); err != nil {
			return err
		}
		email, err := takeProvenEmail(ctx, q, d.Code)
		if err != nil {
			return err
		}
		if s.policyNow(ctx, q, SignupOpen) != SignupOpen {
			return ErrSignupClosed
		}
		if err := s.admitted(ctx, q, email, true); err != nil {
			return err
		}
		if err := accounts.CheckNewHandle(ctx, q, d.Handle); err != nil {
			return err
		}
		if user, err = q.CreateUserWithID(ctx, store.CreateUserWithIDParams{ID: d.UserID, Handle: d.Handle, DisplayName: d.DisplayName}); err != nil {
			return err
		}
		if err := setProvenEmail(ctx, q, &user, email); err != nil {
			return err
		}
		if err := recordarIdioma(ctx, q, &user); err != nil {
			return err
		}
		if err := q.AddCredential(ctx, store.AddCredentialParams{CredentialID: cred.ID, UserID: user.ID, Name: "Primera passkey", Credential: credJSON}); err != nil {
			return err
		}
		if onCreate != nil {
			if err := onCreate(ctx, q, user); err != nil {
				return err
			}
		}
		return audit.Write(ctx, q, audit.Event{ActorID: user.ID, ActorKind: "person", Action: audit.SignUp, ResourceKind: "user", ResourceID: user.Handle, IP: c.IP,
			Detail: map[string]any{"proveedor": "correo"}})
	})
	if err != nil {
		if isUniqueViolation(err) {
			return store.User{}, "", ErrHandleUnavailable
		}
		return store.User{}, "", err
	}
	c.Proof = ProofPasskey
	tok, err := s.NewSession(ctx, user.ID, c)
	return user, tok, err
}

// ---- recuperar el acceso ----

// RecoveryCandidates son las cuentas que la dirección de ese código, ya escrito, permite recuperar.
func (s *Service) RecoveryCandidates(ctx context.Context, code uuid.UUID) ([]store.User, error) {
	email, verified, err := s.PendingEmail(ctx, code, CodeRecover)
	if err != nil || !verified {
		return nil, errRecoverAgain
	}
	return s.q.ListAccountsByProvenEmail(ctx, email)
}

type recoveryGrant struct {
	UserID uuid.UUID `json:"user_id"`
}

// GrantRecovery gasta el código y deja un permiso de diez minutos cuyo único uso es registrar una passkey nueva. No es una
// sesión: con TOTP, quien llama exige antes el segundo factor.
func (s *Service) GrantRecovery(ctx context.Context, user uuid.UUID) (uuid.UUID, error) {
	data, _ := json.Marshal(recoveryGrant{UserID: user})
	return s.q.CreateCeremony(ctx, store.CreateCeremonyParams{Kind: "recuperar", UserID: &user, Data: data, ExpiresAt: ts(s.now().Add(10 * time.Minute))})
}

// SpendRecoveryCode gasta el código de recuperación y comprueba que demuestra la cuenta elegida.
func (s *Service) SpendRecoveryCode(ctx context.Context, code, user uuid.UUID) (store.User, error) {
	list, err := s.RecoveryCandidates(ctx, code)
	if err != nil {
		return store.User{}, err
	}
	for _, u := range list {
		if u.ID != user {
			continue
		}
		err := s.inTx(ctx, func(q *store.Queries) error {
			used, err := q.TakeVerifiedEmailCode(ctx, store.TakeVerifiedEmailCodeParams{ID: code, Purpose: CodeRecover})
			if err != nil {
				return errRecoverAgain
			}
			if err := q.DeleteEmailCodes(ctx, used.Email); err != nil {
				return err
			}
			return q.DeleteRecoveryEmailCodesOfUser(ctx, u.ID)
		})
		if err != nil {
			return store.User{}, err
		}
		return u, nil
	}
	return store.User{}, errRecoverAgain
}

// TakeSecondFactor gasta un reto de segundo factor sin abrir sesión (la recuperación por correo abre la suya después).
func (s *Service) TakeSecondFactor(ctx context.Context, id uuid.UUID) error {
	if _, err := s.q.TakeSecondFactorChallenge(ctx, id); err != nil {
		return ErrNoChallenge
	}
	return nil
}

// RecoveryGrant es la cuenta de un permiso de recuperación vivo.
func (s *Service) RecoveryGrant(ctx context.Context, grant uuid.UUID) (store.User, error) {
	row, err := s.q.GetCeremony(ctx, store.GetCeremonyParams{ID: grant, Kind: "recuperar"})
	if err != nil || row.UserID == nil {
		return store.User{}, errRecoverAgain
	}
	u, err := s.q.GetUser(ctx, *row.UserID)
	if err == nil && u.DisabledAt.Valid {
		return store.User{}, ErrAccountDisabled
	}
	return u, err
}

type recoveryPasskeyData struct {
	Grant   uuid.UUID            `json:"grant"`
	Session webauthn.SessionData `json:"session"`
}

// BeginRecoveryPasskey empieza la passkey nueva de quien recupera su cuenta.
func (s *Service) BeginRecoveryPasskey(ctx context.Context, grant uuid.UUID) (uuid.UUID, *protocol.CredentialCreation, error) {
	owner, err := s.RecoveryGrant(ctx, grant)
	if err != nil {
		return uuid.Nil, nil, err
	}
	u, err := s.loadUser(ctx, owner.ID)
	if err != nil {
		return uuid.Nil, nil, err
	}
	creation, session, err := s.newPasskeyOptions(u, webauthn.WithExclusions(webauthn.Credentials(u.creds).CredentialDescriptors()))
	if err != nil {
		return uuid.Nil, nil, err
	}
	data, _ := json.Marshal(recoveryPasskeyData{Grant: grant, Session: *session})
	id, err := s.q.CreateCeremony(ctx, store.CreateCeremonyParams{Kind: "recuperar-passkey", UserID: &owner.ID, Data: data, ExpiresAt: ts(s.now().Add(ceremonyTTL))})
	return id, creation, err
}

// FinishRecoveryPasskey guarda la passkey, avisa a la cuenta y abre una sesión sin confirmar: los cambios sensibles piden
// «confirma que eres tú», como siempre. No quita passkeys ni toca los dos pasos.
func (s *Service) FinishRecoveryPasskey(ctx context.Context, ceremony, grant uuid.UUID, r *http.Request, c Client) (store.User, string, error) {
	row, err := s.q.TakeCeremony(ctx, store.TakeCeremonyParams{ID: ceremony, Kind: "recuperar-passkey"})
	if err != nil {
		return store.User{}, "", errRecoverAgain
	}
	var d recoveryPasskeyData
	if err := json.Unmarshal(row.Data, &d); err != nil {
		return store.User{}, "", err
	}
	owner, err := s.RecoveryGrant(ctx, grant)
	if err != nil || d.Grant != grant {
		return store.User{}, "", errors.Join(err, errRecoverAgain)
	}
	u, err := s.loadUser(ctx, owner.ID)
	if err != nil {
		return store.User{}, "", err
	}
	cred, err := s.wa.FinishRegistration(u, d.Session, r)
	if err != nil {
		return store.User{}, "", fmt.Errorf("%w: %w", ErrPasskey, err)
	}
	credJSON, _ := json.Marshal(cred)
	err = s.inTx(ctx, func(q *store.Queries) error {
		if _, err := q.TakeCeremony(ctx, store.TakeCeremonyParams{ID: grant, Kind: "recuperar"}); err != nil {
			return errRecoverAgain
		}
		name := "Passkey de recuperación" // idioma: no
		if err := q.AddCredential(ctx, store.AddCredentialParams{CredentialID: cred.ID, UserID: owner.ID, Name: name, Credential: credJSON}); err != nil {
			return err
		}
		if _, err := q.RevokeAllSessionsOfUser(ctx, owner.ID); err != nil { // recuperar la cuenta cierra lo que hubiera abierto
			return err
		}
		if err := audit.Write(ctx, q, audit.Event{ActorID: owner.ID, ActorKind: owner.Kind, Action: audit.LoginEmailRecovery, ResourceKind: "user", ResourceID: owner.Handle, IP: c.IP}); err != nil {
			return err
		}
		return audit.Write(ctx, q, audit.Event{ActorID: owner.ID, ActorKind: owner.Kind, Action: audit.PasskeyAdded, ResourceKind: "passkey", ResourceID: name, IP: c.IP})
	})
	if err != nil {
		return store.User{}, "", err
	}
	c.Proof = ProofNone
	tok, err := s.NewSession(ctx, owner.ID, c)
	return owner, tok, err
}
