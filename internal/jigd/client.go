// Package jigd es el cliente del protocolo de jigd: una línea JSON de petición y una de respuesta sobre un socket
// Unix. Es la única puerta de jighub hacia jig (regla de frontera): nada de jighub entra en jigd.
//
// Hoy solo lectura: el cliente se niega a enviar operaciones que no estén en la lista de lectura.
package jigd

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync/atomic"
	"time"

	"jighub/internal/jigdops"
)

// maxLine es el tope de una respuesta (`diff --all` llega en páginas de ~1 MiB; el resto es mucho menor).
const maxLine = 64 << 20

// readOnlyOps son las operaciones del protocolo que jighub puede pedir. Todas leen.
var readOnlyOps = map[string]bool{
	"ping": true, "projects": true, "log": true, "show": true, "diff": true, "cat": true,
	"why": true, "folders": true, "board": true, "verify_status": true, "concerns": true,
	"search": true, "git_mirror": true, "approvals": true, "approval": true, "approval_policy": true, "zone_for": true, "queue": true, "runs": true, "tests": true, "events": true, "tree": true, "blame": true, "git_index": true,
}

// writeOps son las escrituras que jighub envía; cada archivo añade las suyas en su init. Qué pide cada una por red está en
// alcances.go. Las de aprobar (`Approve`, `Reject`) la web solo las llama tras comprobar que quien decide es una persona con
// permiso de aprobar y que no es el autor ni su responsable.
var writeOps = map[string]bool{"approve": true, "reject": true}

// Client habla con un jigd por su socket Unix (New) o por HTTPS con tokens (NewNet). Es seguro para uso concurrente.
type Client struct {
	verified recall[VerifyFull] // recuerdo.go
	queued   recall[Queue]

	socket  string
	timeout time.Duration
	dial    func(ctx context.Context) (net.Conn, error)
	net     *netTransport // transporte de red (NewNet); nil usa el socket

	actAs   actAsProbe  // si jigd deja declarar autores (actas.go)
	bundles atomic.Bool // jigd ya contestó que conoce `git_bundle` (bundle.go)

	noCodeSearch atomic.Int64 // hasta cuándo no se pide `code_search` (UnixNano; codesearch.go)

	trunkAllowed atomic.Pointer[TrunkAllowed]   // en qué troncos puede entrar quien pide (troncos_permiso.go)
	trunkScope   atomic.Pointer[trunkScopeSeen] // si jigd entiende `land:<tronco>`

	approvalSeen atomic.Pointer[approvalCapsSeen] // qué da jigd de lo retenido (aprobaciones_troncos.go)

	wait      time.Duration // cuánto se espera a un jigd que se reinicia (WaitFor, reintentos.go)
	downSince atomic.Int64  // desde cuándo no contesta (UnixNano; 0, contesta)
	answered  atomic.Int64  // cuándo contestó por última vez (UnixNano; timing.go)
	damagedAt atomic.Int64  // cuándo encontró jig algo guardado dañado (UnixNano; danado.go)
	stalledAt atomic.Int64  // cuándo una llamada agotó su plazo sin que contestara a nadie entretanto
	pause     time.Duration // primera pausa ante un `Busy` sin plazo (RetryPause, limite.go); 0: limitedPause

	held atomic.Pointer[map[string]bool] // nombres que no se tocan (en_duda.go)

	review    atomic.Pointer[ReviewRequired] // qué proyectos exigen revisión (revision.go)
	frozen    atomic.Pointer[Frozen]         // ventanas de congelación (congelacion.go)
	freezeCap freezeCap                      // si jigd aplica él las ventanas (congelacion_jigd.go)
	linked    linkedCache                    // qué proyectos solo reciben (solo_recibe.go)
	// fuera: quién lee sin ser miembro (tapado.go).
	fuera atomic.Pointer[func(context.Context, string) bool]

	// Guard, si se pone antes de usar el cliente, puede impedir un `land` o un `graft` (guardia.go).
	Guard Guard
	// Hold, si no es nil, aparta sitio antes de un `land` o un `graft` en `principal` y lo suelta cuando jig contesta (topes
	// por agente). Un error lo impide.
	Hold func(ctx context.Context, project string) (release func(), err error)
}

// Key distingue a este cliente de otro en lo que se guarde de sus respuestas.
func (c *Client) Key() string { return fmt.Sprintf("%p %s", c, c.socket) }

// New crea un cliente para el socket dado.
func New(socket string) *Client {
	c := &Client{socket: socket, timeout: 30 * time.Second}
	c.dial = func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", c.socket)
	}
	return c
}

// Error es un error que jigd devolvió: `code`, `message` y `details` tal cual.
type Error struct {
	Code    string
	Message string
	Op      string
	Details json.RawMessage
	// Limited: jig rechazó por pasar el tope de la identidad (HTTP 429). RetryAfter es lo que pide esperar; 0 si no lo dice.
	Limited    bool
	RetryAfter time.Duration
	// NotJig: el código sale del estado HTTP porque quien contestó no habló como jig (un proxy, una ruta mal puesta).
	NotJig bool
	// NotApplied: jig garantiza que no hizo nada (`TooBusy`, que aquí se llama `Busy` como el del socket).
	NotApplied bool
}

func (e *Error) Error() string {
	if e.Code == CodeOutdated {
		return e.Message
	}
	return fmt.Sprintf("jigd %s: %s: %s", e.Op, e.Code, e.Message)
}

// ByNetwork dice si el cliente va por la red, donde jigd limita cada operación al alcance del token. Por el socket no.
func (c *Client) ByNetwork() bool { return c.net != nil }

// CodeOutdated marca un jigd demasiado viejo para esta versión de jighub. Lo pone el cliente (cuando jigd contesta que no conoce una
// operación o `trunks` viene sin sus campos): las pantallas no preguntan qué sabe hacer jigd, solo enseñan este mensaje.
const CodeOutdated = "Outdated"

// outdated traduce a un mensaje que dice qué hacer lo que contesta un jigd viejo: que no conoce la operación, o que un `land` o un
// `graft` piden una carpeta de trabajo.
func outdated(err error) error {
	var e *Error
	if !errors.As(err, &e) || e.Code != "InvalidArgument" {
		return err
	}
	switch d := e.details(); {
	case d.Reason == ReasonUnknownOp:
		return outdatedErr(e.Op, fmt.Sprintf("no conoce la operación «%s»", e.Op)) // idioma: no (error del protocolo con jigd)
	case (e.Op == "land" || e.Op == "graft") && d.Reason == ReasonMissingArgument && d.Argument == "folder":
		return outdatedErr(e.Op, fmt.Sprintf("su «%s» todavía pide una carpeta de trabajo", e.Op)) // idioma: no (error del protocolo con jigd)
	}
	return err
}

// outdatedErr es el único mensaje de versión: lack dice qué le falta a ese jigd.
func outdatedErr(op, lack string) *Error {
	return &Error{Op: op, Code: CodeOutdated, Message: "jigd es demasiado viejo para esta versión de jighub: " + lack + ". Actualiza jigd a una versión de jig que entre y una cambios sin carpeta de trabajo."} // idioma: no (error del protocolo con jigd)
}

// IsMissing es IsNotFound dicho por jig: sirve para dar por hecho que lo que se pedía ya no existe.
func IsMissing(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == "NotFound" && !e.NotJig
}

// IsNotFound dice si el error es un NotFound de jigd.
func IsNotFound(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == "NotFound"
}

// ErrUnavailable envuelve los fallos de conexión: jigd no corre o el socket no es el esperado.
var ErrUnavailable = errors.New("jigd no responde") // idioma: no (error del protocolo con jigd)

type request struct {
	ID   string         `json:"id"`
	Op   string         `json:"op"`
	Args map[string]any `json:"args"`
}

type response struct {
	ID     string          `json:"id"`
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    string          `json:"code"`
		Message string          `json:"message"`
		Details json.RawMessage `json:"details"`
	} `json:"error"`
}

// call envía una operación y decodifica `result` en out (puede ser nil). Call (metricas.go) lo envuelve para medir.
func (c *Client) call(ctx context.Context, op string, args map[string]any, out any) error {
	err := c.sendWaiting(ctx, op, args, out)
	noteSent(ctx, err)
	return outdated(err)
}

// send es el viaje de ida y vuelta, por el socket o por la red.
func (c *Client) send(ctx context.Context, op string, args map[string]any, out any) error {
	err := c.sendOnce(ctx, op, args, out)
	var je *Error
	if err == nil || errors.As(err, &je) && !errors.Is(err, ErrUnavailable) {
		c.answered.Store(time.Now().UnixNano())
	}
	return quiza(op, err)
}

func (c *Client) sendOnce(ctx context.Context, op string, args map[string]any, out any) error {
	// Toda operación pasa por aquí: además de estar registrada tiene que ser del servidor.
	if !readOnlyOps[op] && !writeOps[op] || !jigdops.Allowed(op) {
		return fmt.Errorf("jigd: la operación %q no es de lectura y jighub no la envía", op) // idioma: no (error del protocolo con jigd)
	}
	if args == nil {
		args = map[string]any{}
	}
	args = withTrunkArg(ctx, op, args)
	if readOnlyOps[op] && (hung(ctx) || c.stalled()) { // ya se esperó en balde (timing.go)
		return sinRespuesta(os.ErrDeadlineExceeded)
	}
	defer timingStart(ctx)()
	outer, t0 := ctx, time.Now()
	ctx, cancel := context.WithTimeout(ctx, c.timeoutFor(op))
	defer cancel()
	// Se mira el reloj y no ctx: el plazo del socket puede saltar antes que el del contexto.
	defer func() {
		noteHung(outer, t0, c.timeoutFor(op))
		c.noteStall(t0, c.timeoutFor(op))
	}()
	id := c.requestID(ctx)
	if c.net != nil {
		return c.net.call(ctx, op, args, id, out)
	}
	conn, err := c.dial(ctx)
	if err != nil {
		return sinRespuesta(err)
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	// Cancelado (quien pedía se fue, o jighub se apaga), una lectura se suelta sin esperar al plazo. Una escritura no: cortada
	// no se sabe si entró.
	if readOnlyOps[op] {
		defer context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Unix(1, 0)) })()
	}
	line, err := json.Marshal(request{ID: id, Op: op, Args: args})
	if err != nil {
		return err
	}
	if _, err := conn.Write(append(line, '\n')); err != nil {
		return sinRespuesta(err)
	}
	raw, err := readLine(bufio.NewReader(conn), maxResponse(op))
	if err != nil {
		return sinRespuesta(err)
	}
	var resp response
	if err := json.Unmarshal(raw, &resp); err != nil {
		return fmt.Errorf("jigd %s: respuesta ilegible: %w", op, err)
	}
	if !resp.OK {
		if resp.Error == nil {
			return &Error{Op: op, Code: "Unknown", Message: "respuesta sin ok ni error"} // idioma: no (error del protocolo con jigd)
		}
		return &Error{Op: op, Code: resp.Error.Code, Message: resp.Error.Message, Details: resp.Error.Details}
	}
	if out == nil {
		return nil
	}
	if err := unmarshalResult(resp.Result, out); err != nil {
		return fmt.Errorf("jigd %s: resultado inesperado: %w", op, err)
	}
	return nil
}

func readLine(r *bufio.Reader, max int) ([]byte, error) {
	var buf []byte
	for {
		chunk, err := r.ReadSlice('\n')
		buf = append(buf, chunk...)
		if len(buf) > max {
			return nil, errors.New("respuesta demasiado grande")
		}
		if err == nil {
			return buf, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) && len(buf) > 0 {
			return buf, nil
		}
		return nil, err
	}
}
