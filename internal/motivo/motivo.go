// Package motivo decide qué se le enseña a una persona de un fallo que se guarda (espejos, importaciones y migraciones): un
// motivo claro, sin rutas del servidor, órdenes, salida cruda de git o de Go, direcciones de su red ni credenciales.
package motivo

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/textos"
)

// Generico es lo que se dice cuando de un texto guardado no se puede rescatar nada.
var Generico = textos.ProyectoBaseBMotivoGenerico.En(idioma.ES)

// crudos son los comienzos tras los que jighub pegaba la salida de git, de Go o del sistema. Desde ahí se cambia todo, también en
// lo que ya estaba guardado.
var crudos = []struct {
	head string
	say  idioma.Texto
}{
	{"git falló: ", textos.ProyectoBaseBMotivoGit},                                            // idioma: no: comienzo que se compara
	{"No se pudo hablar con el servidor de git (", textos.ProyectoBaseBMotivoSinHablar},       // idioma: no: comienzo que se compara
	{"No se pudo ejecutar git en el servidor: ", textos.ProyectoBaseBMotivoSinEjecutar},       // idioma: no: comienzo que se compara
	{"No se pudo contar las confirmaciones: ", textos.ProyectoBaseBMotivoSinContar},           // idioma: no: comienzo que se compara
	{"No se pudo preparar el clon del espejo: ", textos.ProyectoBaseBMotivoSinClon},           // idioma: no: comienzo que se compara
	{"No se pudo preparar la conexión del espejo: ", textos.ProyectoBaseBMotivoSinConexion},   // idioma: no: comienzo que se compara
	{"No se pudo leer la historia del origen: ", textos.ProyectoBaseBMotivoSinHistoria},       // idioma: no: comienzo que se compara
	{"No se pudo traer el espejo git de jig: ", textos.ProyectoBaseBMotivoSinCopia},           // idioma: no: comienzo que se compara
	{"No se pudo leer la confirmación ", textos.ProyectoBaseBMotivoSinLeer},                   // idioma: no: comienzo que se compara
	{"No se pudo armar la confirmación sintética de ", textos.ProyectoBaseBMotivoSinPreparar}, // idioma: no: comienzo que se compara
	{"No se pudo leer el árbol de la cabeza de jig: ", textos.ProyectoBaseBMotivoSinEstado},   // idioma: no: comienzo que se compara
	{"No se pudo mirar el repositorio: ", textos.ProyectoBaseBMotivoSinMirar},                 // idioma: no: comienzo que se compara
	{"jighub no puede leer el espejo git de jig (", textos.ProyectoBaseBMotivoSinCopia},       // idioma: no: comienzo que se compara
	{"jig no dijo dónde está su espejo git", textos.ProyectoBaseBMotivoSinCopia},              // idioma: no: comienzo que se compara
}

var (
	// credencial es el usuario (o token) puesto dentro de una dirección http.
	credencial = regexp.MustCompile(`(?i)\b(https?://)[^/\s@]+@`)
	// interno son las señas de que un texto trae detalles del servidor. Las rutas cuentan si empiezan el texto o van sueltas: la
	// ruta de una dirección o de un archivo del repositorio no.
	interno = regexp.MustCompile(`SQLSTATE|exit status \d|signal: |\bfatal: |\b(?:dial|read|write) (?:tcp|udp|unix)\b|\bjigd [a-z_]+: |medir el repositorio|failed to connect to |goroutine \d+|panic: |runtime error|\blookup \S+ on |x509: |\btls: ` +
		`|(?:^|[\s'"«(=])/(?:var|tmp|home|root|srv|opt|etc|usr|data|private|Users|mnt|run|app|proc|Library)/` + // idioma: no: expresión regular
		`|(?:^|[\s(])(?:\d{1,3}\.){3}\d{1,3}:\d+|\[[0-9a-fA-F:]*::[0-9a-fA-F:]*\]:\d+`)
)

// Limpio deja un texto de fallo listo para guardar o enseñar. Uno que ya está escrito para la persona sale igual.
func Limpio(s string) string {
	s = credencial.ReplaceAllString(s, "$1")
	for _, c := range crudos {
		if i := strings.Index(s, c.head); i >= 0 {
			s = s[:i] + c.say.En(idioma.ES)
		}
	}
	if interno.MatchString(s) {
		return Generico
	}
	return s
}

// LimpioEn es Limpio en el idioma de ctx: traduce lo que Limpio pone, no lo que ya venía escrito.
func LimpioEn(ctx context.Context, s string) string {
	s = Limpio(s)
	if s == Generico {
		return textos.ProyectoBaseBMotivoGenerico.T(ctx)
	}
	for _, c := range crudos {
		if rest, ok := strings.CutSuffix(s, c.say.En(idioma.ES)); ok {
			return rest + c.say.T(ctx)
		}
	}
	return s
}

// De es el texto de err para una persona: el suyo si ya viene escrito para ella y, si no, fallback; el original va al registro.
func De(err error, fallback string) string {
	if err == nil {
		return ""
	}
	var own interface{ UserMessage() string }
	if errors.As(err, &own) {
		return own.UserMessage()
	}
	var je *jigd.Error
	if errors.As(err, &je) || errors.Is(err, jigd.ErrUnavailable) {
		return Limpio(jigd.Plain(err))
	}
	if !delSistema(err) {
		if msg := err.Error(); Limpio(msg) == msg {
			return msg
		}
	}
	slog.Warn("fallo del servidor que no se le enseña a la persona", "error", err)
	return fallback
}

// delSistema dice si err viene de la máquina, la red, la base o una orden: su texto nunca es para la persona.
func delSistema(err error) bool {
	return errors.As(err, new(*fs.PathError)) || errors.As(err, new(*os.LinkError)) || errors.As(err, new(*os.SyscallError)) ||
		errors.As(err, new(*exec.ExitError)) || errors.As(err, new(*net.OpError)) || errors.As(err, new(*net.DNSError)) ||
		errors.As(err, new(*url.Error)) || errors.As(err, new(*pgconn.PgError)) || errors.As(err, new(*pgconn.ConnectError)) ||
		errors.Is(err, pgx.ErrNoRows) || errors.Is(err, pgx.ErrTxClosed) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}
