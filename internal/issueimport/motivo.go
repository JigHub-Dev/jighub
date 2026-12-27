package issueimport

// Lo que ve quien importa o mantiene el proyecto es un motivo en español según la clase de fallo; el detalle técnico va al registro,
// sin el token ni las credenciales de una dirección.

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"net"
	"regexp"
	"strings"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/md"
	"jighub/internal/quota"
	"jighub/internal/textos"
	"jighub/internal/tope"
)

// plainErr es un fallo ya escrito para la persona. cause solo sirve a errors.Is: su texto no se enseña.
type plainErr struct {
	msg   string
	cause error
}

func (e *plainErr) Error() string { return e.msg }
func (e *plainErr) Unwrap() error { return e.cause }

var (
	urlUserRE  = regexp.MustCompile(`://[^/\s"']*@`)
	urlQueryRE = regexp.MustCompile(`\?[^\s"']+`)
)

// Frase es algo que una importación dice a una persona, escrito en la lengua de quien lo lee. En español es además lo que va a
// la API, a la auditoría y a los registros.
type Frase func(context.Context) string

func (f Frase) es() string { return f(idioma.Con(context.Background(), "es")) }

func say1[A any](t idioma.Con1[A], a A) Frase {
	return func(ctx context.Context) string { return t.T(ctx, a) }
}

func say2[A, B any](t idioma.Con2[A, B], a A, b B) Frase {
	return func(ctx context.Context) string { return t.T(ctx, a, b) }
}

func say3[A, B, C any](t idioma.Con3[A, B, C], a A, b B, c C) Frase {
	return func(ctx context.Context) string { return t.T(ctx, a, b, c) }
}

// sayings guarda cómo se lee en la web cada aviso que se anotó en español.
type sayings map[string]Frase

func (m *sayings) add(f Frase) string {
	s := f.es()
	if *m == nil {
		*m = sayings{}
	}
	(*m)[s] = f
	return s
}

// in es el aviso s en la lengua de ctx; uno que no se anotó queda como está.
func (m sayings) in(ctx context.Context, s string) string {
	if f, ok := m[s]; ok {
		return f(ctx)
	}
	return s
}

// bilingual es un error escrito para la persona: say lo compone y err es la clase de fallo que ven errors.Is y errors.As.
type bilingual struct {
	say Frase
	err error
}

func (e *bilingual) Error() string                      { return e.say.es() }
func (e *bilingual) Unwrap() error                      { return e.err }
func (e *bilingual) Mensaje(ctx context.Context) string { return e.say(ctx) }

// listed junta nombres entre comillas, con las de la lengua de ctx.
func listed(ctx context.Context, names []string) string {
	return strings.Join(names, textos.IssuesIImpEntre.T(ctx))
}

// full es err entero para quien lee en español y su traducción para los demás.
func full(err error) Frase {
	return func(ctx context.Context) string {
		if idioma.Actual(ctx) == idioma.ES {
			return err.Error()
		}
		return idioma.Mensaje(ctx, err)
	}
}

// reasonSay es Reason en la lengua de quien mira.
func reasonSay(err error) Frase {
	es := Reason(err)
	return func(ctx context.Context) string {
		if idioma.Actual(ctx) == idioma.ES {
			return es
		}
		var data interface{ Mensaje(context.Context) string }
		var said interface{ Texto() idioma.Texto }
		var plain *plainErr
		var account *accounts.Error
		switch {
		case errors.As(err, &data):
			return data.Mensaje(ctx)
		case errors.As(err, &said):
			return said.Texto().T(ctx)
		case errors.As(err, &plain):
			return plain.msg
		case errors.As(err, &account):
			return idioma.Mensaje(ctx, account)
		}
		if es == textos.IssuesIImpFalloInterno.En(idioma.ES) {
			return textos.IssuesIImpFalloInterno.T(ctx)
		}
		return es
	}
}

// scrub quita de un texto el token, el usuario de las direcciones y sus consultas.
func scrub(s, token string) string {
	if token != "" {
		s = strings.ReplaceAll(s, token, "***")
	}
	return urlQueryRE.ReplaceAllString(urlUserRE.ReplaceAllString(s, "://***@"), "?***")
}

// technical anota el detalle de un fallo hablando con el origen y devuelve solo say.
func (c *Core) technical(say Frase, err error) error {
	msg := say.es()
	slog.Warn("importar: falló una petición al origen", "origen", c.name, "motivo", msg, "error", scrub(err.Error(), c.token))
	return &bilingual{say, &plainErr{msg: msg}}
}

// unreadable es «lo que contestó el origen no se entiende».
func (c *Core) unreadable(err error) error {
	return c.technical(say1(textos.IssuesIImpNoSeEntiende, c.name), err)
}

// Unreadable es unreadable para quien lee la API con GetJSON o Items y decodifica cada elemento por su cuenta.
func Unreadable(origin string, err error) error {
	return (&Core{name: origin}).unreadable(err)
}

// transport traduce un fallo de red. Si se acabó el contexto de quien pide, sigue contando como tal para errors.Is.
func (c *Core) transport(ctx context.Context, err error) error {
	say := say1(textos.IssuesIImpConexion, c.name)
	var dns *net.DNSError
	var cert *tls.CertificateVerificationError
	var ne net.Error
	switch {
	case errors.As(err, &dns):
		say = say1(textos.IssuesIImpSinServidor, c.name)
	case errors.As(err, &cert):
		say = say1(textos.IssuesIImpCertificado, c.name)
	case errors.As(err, &ne) && ne.Timeout():
		say = say1(textos.IssuesIImpTardo, c.name)
	}
	if cerr := ctx.Err(); cerr != nil {
		return &bilingual{say, &plainErr{msg: say.es(), cause: cerr}}
	}
	if cert != nil { // un certificado malo no se arregla esperando
		return c.technical(say, err)
	}
	return unreachable{c.technical(say, err)}
}

// ErrUnreachable marca un fallo pasajero del origen: no contestó o contestó con un 5xx. Repetir más tarde suele bastar.
var ErrUnreachable = errors.New("origen inalcanzable") // idioma: no (error interno: se compara, no se pinta)

type unreachable struct{ error }

func (u unreachable) Unwrap() error        { return u.error }
func (u unreachable) Is(target error) bool { return target == ErrUnreachable }

// Stop es un motivo para parar una importación que quien la pidió puede leer (lo usa la comprobación de la web).
func Stop(msg string) error { return &plainErr{msg: msg} }

// StopIn es Stop con el motivo en los dos idiomas.
func StopIn(why idioma.Texto) error { return &bilingual{why.T, &plainErr{msg: why.En(idioma.ES)}} }

// Reason es el motivo de un fallo como se le dice a la persona. Los errores escritos para ella pasan tal cual; del resto solo se
// dice que falló jighub, y el detalle queda en el registro.
func Reason(err error) string {
	var (
		plain   *plainErr
		origin  *originErr
		rate    *RateLimitError
		limit   *limitError
		budget  *budgetError
		page    *pageError
		memory  *tope.MemoryError
		account *accounts.Error
		full    *quota.Exceeded
	)
	switch {
	case errors.As(err, &plain):
		return plain.msg
	case errors.As(err, &origin):
		return origin.msg
	case errors.As(err, &rate):
		return rate.Error()
	case errors.As(err, &limit):
		return limit.msg
	case errors.As(err, &budget):
		return budget.msg
	case errors.As(err, &page):
		return page.msg
	case errors.As(err, &memory):
		return memory.UserMessage()
	case errors.As(err, &account):
		return account.Msg
	case errors.As(err, &full):
		return full.Error()
	case errors.Is(err, authz.ErrRevoked), errors.Is(err, ErrLimit):
		return err.Error()
	case errors.Is(err, authz.ErrDiskFull):
		return authz.DiskFullMessage
	}
	for _, known := range []error{issues.ErrSectionOff, md.ErrUnreadable, md.ErrUnavailable, issues.ErrImportTitle, labels.ErrName, labels.ErrColor, labels.ErrDesc, labels.ErrTaken} {
		if errors.Is(err, known) {
			return known.Error()
		}
	}
	slog.Error("importar: fallo interno", "error", scrub(err.Error(), ""))
	return textos.IssuesIImpFalloInterno.En(idioma.ES)
}
