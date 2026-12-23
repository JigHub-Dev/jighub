package sites

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"jighub/internal/secretbox"
)

// Un sitio que no es público se abre con dos firmas del mismo contenido: el pase, que jighub entrega en la dirección tras
// comprobar la sesión y que dura un minuto, y la cookie que el host del sitio da a cambio. Ninguna concede nada por sí sola:
// en cada petición se vuelve a comprobar la sesión y el permiso. Además el pase solo se canjea en el navegador que lo pidió: el
// host del sitio le deja un secreto en una cookie antes de mandarlo a jighub, y el pase lleva firmada la huella de ese secreto.
// La huella viaja en la dirección; el secreto, nunca.
const (
	KindPass   = "pase"
	KindCookie = "cookie"

	PassTTL   = time.Minute
	CookieTTL = 8 * time.Hour
	// NonceTTL es lo que dura el secreto del navegador: lo bastante para entrar en jighub por el camino.
	NonceTTL = time.Hour
)

// NewNonce es un secreto nuevo para el navegador.
func NewNonce() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // no falla: si no hay azar, el proceso cae
	return base64.RawURLEncoding.EncodeToString(b)
}

// Challenge es la huella de un secreto: lo que puede ir en una dirección y dentro de un pase.
func Challenge(nonce string) string {
	sum := sha256.Sum256([]byte(nonce))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// ValidToken dice si s tiene la forma de un secreto o de su huella (32 bytes en base64 de URL).
func ValidToken(s string) bool {
	if len(s) != base64.RawURLEncoding.EncodedLen(32) {
		return false
	}
	_, err := base64.RawURLEncoding.DecodeString(s)
	return err == nil
}

// Claims es a qué está atado un pase o una cookie: ese host, ese proyecto, esa persona y esa sesión.
type Claims struct {
	Host    string // la etiqueta de host, con su prefijo si es una vista previa
	Project uuid.UUID
	User    uuid.UUID
	Session uuid.UUID
	Browser string // Challenge del secreto del navegador que puede canjear el pase; vacío en la cookie
	Expires time.Time
}

// BoundTo dice si el pase se pidió para el navegador que tiene nonce. Un pase sin huella no es de ninguno.
func (c Claims) BoundTo(nonce string) bool {
	return ValidToken(nonce) && subtle.ConstantTimeCompare([]byte(c.Browser), []byte(Challenge(nonce))) == 1
}

// Signer firma y comprueba pases y cookies.
type Signer struct {
	key []byte
	old [][]byte // de la clave anterior mientras se rota: solo verifican, para no cerrar a nadie el sitio
}

// NewSigner deriva su clave de la clave maestra de la instalación.
func NewSigner(master []byte) Signer {
	derive := func(master []byte) []byte {
		m := hmac.New(sha256.New, master)
		m.Write([]byte("jighub project sites v1"))
		return m.Sum(nil)
	}
	s := Signer{key: derive(master)}
	for _, old := range secretbox.Claves(master)[1:] {
		s.old = append(s.old, derive(old))
	}
	return s
}

// signed dice si sig es la firma de payload con la clave o con la anterior.
func (s Signer) signed(payload, sig []byte) bool {
	if hmac.Equal(sig, s.mac(payload)) {
		return true
	}
	return slices.ContainsFunc(s.old, func(key []byte) bool { return hmac.Equal(sig, Signer{key: key}.mac(payload)) })
}

func (s Signer) mac(payload []byte) []byte {
	m := hmac.New(sha256.New, s.key)
	m.Write(payload)
	return m.Sum(nil)
}

// Seal devuelve c firmado como kind.
func (s Signer) Seal(kind string, c Claims) string {
	payload := []byte(strings.Join([]string{kind, c.Host, c.Project.String(), c.User.String(), c.Session.String(), c.Browser,
		strconv.FormatInt(c.Expires.Unix(), 10)}, "|"))
	e := base64.RawURLEncoding
	return e.EncodeToString(payload) + "." + e.EncodeToString(s.mac(payload))
}

// Open comprueba la firma, que sea de ese kind y que no haya vencido. Quien llama compara Host y Project con los del sitio.
func (s Signer) Open(kind, token string, now time.Time) (Claims, bool) {
	if len(s.key) == 0 || len(token) > 1024 {
		return Claims{}, false
	}
	body, sig, ok := strings.Cut(token, ".")
	if !ok {
		return Claims{}, false
	}
	e := base64.RawURLEncoding
	payload, err := e.DecodeString(body)
	if err != nil {
		return Claims{}, false
	}
	mac, err := e.DecodeString(sig)
	if err != nil || !s.signed(payload, mac) {
		return Claims{}, false
	}
	f := strings.Split(string(payload), "|")
	if len(f) != 7 || f[0] != kind {
		return Claims{}, false
	}
	project, err1 := uuid.Parse(f[2])
	user, err2 := uuid.Parse(f[3])
	session, err3 := uuid.Parse(f[4])
	exp, err4 := strconv.ParseInt(f[6], 10, 64)
	if err1 != nil || err2 != nil || err3 != nil || err4 != nil || !now.Before(time.Unix(exp, 0)) {
		return Claims{}, false
	}
	return Claims{Host: f[1], Project: project, User: user, Session: session, Browser: f[5], Expires: time.Unix(exp, 0)}, true
}

// Budget es el tope de bytes que se mandan por clave (una dirección o un sitio) en una ventana. Se aparta lo que puede llegar
// a salir antes de mandarlo y se devuelve lo que no salió: varias peticiones a la vez no lo pasan.
type Budget struct {
	mu     sync.Mutex
	max    int64
	window time.Duration
	now    func() time.Time
	m      map[string]*spent
}

type spent struct {
	start time.Time
	bytes int64
}

// maxBudgetKeys acota la memoria del contador.
const maxBudgetKeys = 50000

func NewBudget(max int64, window time.Duration) *Budget {
	return &Budget{max: max, window: window, now: time.Now, m: map[string]*spent{}}
}

// Reserve aparta n bytes de la clave. Con ok, done se llama con lo que de verdad salió. Sin ok, retry dice cuánto falta.
func (b *Budget) Reserve(key string, n int64) (done func(sent int64), retry time.Duration, ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	e := b.m[key]
	if e == nil || now.Sub(e.start) >= b.window {
		if len(b.m) >= maxBudgetKeys {
			for k, v := range b.m {
				if now.Sub(v.start) >= b.window {
					delete(b.m, k)
				}
			}
			if len(b.m) >= maxBudgetKeys {
				b.m = map[string]*spent{}
			}
		}
		e = &spent{start: now}
		b.m[key] = e
	}
	if e.bytes+n > b.max {
		return nil, e.start.Add(b.window).Sub(now), false
	}
	e.bytes += n
	return func(sent int64) {
		b.mu.Lock()
		defer b.mu.Unlock()
		if unused := n - sent; unused > 0 {
			e.bytes -= unused
		}
	}, 0, true
}
