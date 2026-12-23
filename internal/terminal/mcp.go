package terminal

// «jh mcp»: un servidor MCP por la entrada y la salida estándar que reenvía a /mcp del servidor de la sesión, para conectar un
// cliente sin poner el token en su configuración. No sabe de herramientas: pasa cada mensaje de la conexión de la entrada a una
// de HTTP, las dos del SDK. /mcp no guarda sesiones, así que cada mensaje lleva la suya: uno que falla no rompe las demás y
// cancelar una llamada corta su petición. Por la salida solo va el protocolo.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/terminalid"
)

const cabeceraVersionMCP = "Mcp-Protocol-Version"

type puenteMCP struct {
	p                    *peticion
	base, destino, token string
	cli                  *http.Client // no sigue redirecciones
	local                mcp.Connection

	candado sync.Mutex // lo de abajo y los errores
	version string     // la que acordó «initialize»
	enCurso map[jsonrpc.ID]context.CancelFunc
}

type sinCerrar struct{ io.Writer }

func (sinCerrar) Close() error { return nil }

func (p *peticion) servirMCP() error {
	s, err := p.sesionVigente("")
	if err != nil {
		return err
	}
	if s.Clase != claseToken {
		return sinTokenMCP(s.Servidor)
	}
	q := url.Values{}
	if v, ok := p.valores["conjuntos"]; ok {
		q.Set("toolsets", v)
	}
	if p.marcas["solo-lectura"] {
		q.Set("readonly", "1")
	}
	destino := s.Servidor + "/mcp"
	if len(q) > 0 {
		destino += "?" + q.Encode()
	}
	ctx, cortar := context.WithCancel(p.ctx)
	defer cortar()
	// La salida va sin el filtro de la terminal: cambiaría los mensajes.
	local, err := (&mcp.IOTransport{Reader: io.NopCloser(p.e.Entrada), Writer: sinCerrar{p.e.Salida}}).Connect(ctx)
	if err != nil {
		return fallo(salidaOtro, "No se pudo abrir la entrada.")
	}
	defer local.Close()
	pu := &puenteMCP{p: p, base: s.Servidor, destino: destino, token: s.Token, cli: clienteHTTP(s.Servidor, p.e.Transporte), local: local,
		enCurso: map[jsonrpc.ID]context.CancelFunc{}}
	if p.e.EntradaEsTerminal {
		p.avisa(terminalid.Nombre + " mcp: esperando mensajes por la entrada. Esta orden la arranca tu cliente: claude mcp add jighub -- " +
			terminalid.Nombre + " mcp")
	}
	var tareas sync.WaitGroup
	for {
		msg, err := local.Read(ctx)
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			cortar()
			tareas.Wait()
			if p.ctx.Err() != nil {
				return nil
			}
			return fallo(salidaOtro, "Por la entrada llegó algo que no es un mensaje MCP.")
		}
		req, _ := msg.(*jsonrpc.Request)
		if req != nil && req.Method == "notifications/cancelled" {
			pu.cancelar(req.Params) // sin sesiones, al servidor no le dice nada: lo que la corta es soltar su petición
			continue
		}
		llamada, fin := context.WithTimeout(ctx, plazo)
		if req == nil || !req.IsCall() || req.Method == "initialize" { // en orden: lo que sigue depende de ellos
			pu.enviar(ctx, llamada, msg, req)
			fin()
			continue
		}
		pu.candado.Lock()
		pu.enCurso[req.ID] = fin
		pu.candado.Unlock()
		tareas.Go(func() {
			defer func() {
				pu.candado.Lock()
				delete(pu.enCurso, req.ID)
				pu.candado.Unlock()
				fin()
			}()
			pu.enviar(ctx, llamada, msg, req)
		})
	}
	tareas.Wait()
	return nil
}

// sinTokenMCP es lo que se dice con la sesión de una persona: /mcp no acepta tokens de la API.
func sinTokenMCP(base string) error {
	jh := terminalid.Nombre
	carpeta := variableConfig + "=\"$HOME/." + jh + "-mcp\""
	return fallo(salidaSesion, "En "+base+" entraste como persona, con código: ese token es de la API y /mcp no lo acepta.\n"+
		"«"+jh+" mcp» pide un token personal o de agente. Créalo en "+base+"/ajustes/tokens (o en "+base+"/ajustes/agentes) y entra con él en otra carpeta, para no cerrar tu sesión:\n"+
		"  "+carpeta+" "+jh+" entrar "+base+" --con-token < archivo\n"+
		"  claude mcp add jighub --env "+carpeta+" -- "+jh+" mcp")
}

// enviar pasa un mensaje al servidor y, si es una llamada, escribe lo que llegue hasta su respuesta. `fuera` vive lo que el
// programa; `llamada`, lo que este mensaje.
func (pu *puenteMCP) enviar(fuera, llamada context.Context, msg jsonrpc.Message, req *jsonrpc.Request) {
	via := &viaMCP{puente: pu}
	cli := *pu.cli
	cli.Transport = via
	remoto, err := (&mcp.StreamableClientTransport{Endpoint: pu.destino, HTTPClient: &cli, MaxRetries: -1, DisableStandaloneSSE: true}).Connect(llamada)
	if err == nil {
		defer remoto.Close()
		err = remoto.Write(llamada, msg)
	}
	for err == nil && req != nil && req.IsCall() {
		var llega jsonrpc.Message
		if llega, err = remoto.Read(llamada); err != nil {
			break
		}
		r, final := llega.(*jsonrpc.Response)
		final = final && r.ID == req.ID
		if final && req.Method == "initialize" {
			pu.anotarVersion(r.Result)
		}
		_ = pu.local.Write(fuera, llega)
		if final {
			return
		}
	}
	if err == nil || errors.Is(llamada.Err(), context.Canceled) { // una llamada cancelada no espera respuesta
		return
	}
	motivo := via.motivo
	if motivo == nil {
		motivo = &jsonrpc.Error{Code: jsonrpc.CodeInternalError, Message: pu.sinRespuesta(err)}
	}
	motivo.Message = pu.p.ocultos.tapa(motivo.Message)
	pu.candado.Lock()
	pu.p.avisa(terminalid.Nombre + " mcp: " + limpiar(motivo.Message))
	pu.candado.Unlock()
	if req != nil && req.IsCall() {
		_ = pu.local.Write(fuera, &jsonrpc.Response{ID: req.ID, Error: motivo})
	}
}

// sinRespuesta dice por qué no hubo respuesta del servidor.
func (pu *puenteMCP) sinRespuesta(err error) string {
	var red *url.Error
	if errors.As(err, &red) {
		return fmt.Sprintf("No se pudo hablar con %s: %v", pu.base, red.Err) + pistaRed(red.Err)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return pu.base + " no contestó a tiempo. Si ibas a escribir algo, mira si llegó antes de repetir."
	}
	return "No se pudo pasar el mensaje a " + pu.base + ": " + linea(err.Error())
}

func (pu *puenteMCP) anotarVersion(resultado json.RawMessage) {
	var r struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if json.Unmarshal(resultado, &r) == nil {
		pu.candado.Lock()
		pu.version = r.ProtocolVersion
		pu.candado.Unlock()
	}
}

func (pu *puenteMCP) cancelar(params json.RawMessage) {
	var c struct {
		RequestID any `json:"requestId"`
	}
	if json.Unmarshal(params, &c) != nil {
		return
	}
	id, err := jsonrpc.MakeID(c.RequestID)
	if err != nil {
		return
	}
	pu.candado.Lock()
	defer pu.candado.Unlock()
	if fin := pu.enCurso[id]; fin != nil {
		fin()
	}
}

// viaMCP es el camino de un mensaje: pone el token solo hacia el servidor de la sesión y se queda con su «no», que el SDK reduce
// al nombre del estado.
type viaMCP struct {
	puente *puenteMCP
	motivo *jsonrpc.Error
}

func (v *viaMCP) RoundTrip(r *http.Request) (*http.Response, error) {
	pu := v.puente
	if r.URL.Scheme+"://"+strings.ToLower(r.URL.Host) != pu.base {
		return nil, errors.New("esa dirección no es la del servidor de la sesión")
	}
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+pu.token)
	r.Header.Set("User-Agent", agenteHTTP())
	// El SDK solo la pone si es él quien hizo «initialize».
	pu.candado.Lock()
	version := pu.version
	pu.candado.Unlock()
	if version != "" && r.Header.Get(cabeceraVersionMCP) == "" {
		r.Header.Set(cabeceraVersionMCP, version)
	}
	res, err := pu.cli.Transport.RoundTrip(r)
	if err != nil || (res.StatusCode >= 200 && res.StatusCode < 300) {
		return res, err
	}
	datos, _ := io.ReadAll(io.LimitReader(res.Body, maxCabeceras))
	res.Body.Close()
	res.Body = io.NopCloser(bytes.NewReader(datos))
	v.motivo = motivoMCP(res, datos)
	return res, nil
}

// motivoMCP es el error de una respuesta que no es 2xx: el del protocolo, tal cual, o el de jighub.
func motivoMCP(res *http.Response, datos []byte) *jsonrpc.Error {
	if m, err := jsonrpc.DecodeMessage(datos); err == nil {
		if r, ok := m.(*jsonrpc.Response); ok {
			var e *jsonrpc.Error
			if errors.As(r.Error, &e) {
				return e
			}
		}
	}
	texto := "El servidor quiso mandarte a otra dirección y no se sigue. Comprueba la dirección con la que entraste."
	if res.StatusCode < 300 || res.StatusCode >= 400 {
		texto = errorAPI(&respuesta{estado: res.StatusCode, datos: datos, cab: res.Header}).msg
	}
	return &jsonrpc.Error{Code: jsonrpc.CodeInternalError, Message: texto}
}
