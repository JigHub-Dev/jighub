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
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/md"
	"jighub/internal/quota"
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

// scrub quita de un texto el token, el usuario de las direcciones y sus consultas.
func scrub(s, token string) string {
	if token != "" {
		s = strings.ReplaceAll(s, token, "***")
	}
	return urlQueryRE.ReplaceAllString(urlUserRE.ReplaceAllString(s, "://***@"), "?***")
}

// technical anota el detalle de un fallo hablando con el origen y devuelve solo msg.
func (c *Core) technical(msg string, err error) error {
	slog.Warn("importar: falló una petición al origen", "origen", c.name, "motivo", msg, "error", scrub(err.Error(), c.token))
	return &plainErr{msg: msg}
}

// unreadable es «lo que contestó el origen no se entiende».
func (c *Core) unreadable(err error) error {
	return c.technical("la respuesta de "+c.name+" no se entiende", err)
}

// Unreadable es unreadable para quien lee la API con GetJSON o Items y decodifica cada elemento por su cuenta.
func Unreadable(origin string, err error) error {
	return (&Core{name: origin}).unreadable(err)
}

// transport traduce un fallo de red. Si se acabó el contexto de quien pide, sigue contando como tal para errors.Is.
func (c *Core) transport(ctx context.Context, err error) error {
	msg := "no pude hablar con " + c.name + ": la conexión falló"
	var dns *net.DNSError
	var cert *tls.CertificateVerificationError
	var ne net.Error
	switch {
	case errors.As(err, &dns):
		msg = "no pude hablar con " + c.name + ": no se encuentra ese servidor"
	case errors.As(err, &cert):
		msg = "no pude hablar con " + c.name + ": su certificado no es válido"
	case errors.As(err, &ne) && ne.Timeout():
		msg = c.name + " tardó demasiado en contestar"
	}
	if cerr := ctx.Err(); cerr != nil {
		return &plainErr{msg: msg, cause: cerr}
	}
	return c.technical(msg, err)
}

// Stop es un motivo para parar una importación que quien la pidió puede leer (lo usa la comprobación de la web).
func Stop(msg string) error { return &plainErr{msg: msg} }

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
	return "falló algo en jighub; el detalle quedó en el registro del servidor"
}
