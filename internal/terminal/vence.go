package terminal

// El aviso de que el token vence pronto. El servidor lo dice en una cabecera (internal/api/api.go) mientras el token todavía
// sirve; aquí se recoge de cualquier respuesta de la orden y se dice por la salida de errores, una vez al día por sesión.

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	reglas "jighub/internal/nombres"
	"jighub/internal/terminalid"
)

const (
	cabeceraVencimiento = "Jighub-Token-Expires"
	// cabeceraAgente es el nombre con que trabaja quien pide (JIG_AGENT); cabeceraRecados, cuántos recados le esperan.
	cabeceraAgente  = "Jighub-Agent"
	cabeceraRecados = "Jighub-Errands"
)

var reNombreDeAgente = reglas.Nueva(`^[\p{L}0-9][\p{L}0-9._/-]*$`, 64)

// claveVencimiento es dónde lleva el contexto de la orden su vencimientoOido.
type claveVencimiento struct{}

// vencimientoOido es el vencimiento más cercano que dijo algún servidor durante la orden.
type vencimientoOido struct {
	mu       sync.Mutex
	cuando   time.Time
	servidor string
	agente   bool
	// cambio: salió alguna petición con token que no solo lee.
	cambio bool
	// como es el nombre con que trabaja el agente («» si no lo dice); recados, los que el servidor avisó y aún no se trajeron.
	como    string
	recados int
}

// tomarRecados dice cuántos avisó el servidor y los da por atendidos.
func (v *vencimientoOido) tomarRecados() int {
	if v == nil {
		return 0
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	n := v.recados
	v.recados = 0
	return n
}

func (v *vencimientoOido) huboCambios() bool {
	if v == nil {
		return false
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.cambio
}

// oyeVencimiento mira la cabecera en cada respuesta a una petición con token: todas salen por clienteHTTP.
type oyeVencimiento struct{ rt http.RoundTripper }

func (o oyeVencimiento) RoundTrip(req *http.Request) (*http.Response, error) {
	v, hay := req.Context().Value(claveVencimiento{}).(*vencimientoOido)
	token, conToken := strings.CutPrefix(req.Header.Get("Authorization"), "Bearer ")
	if hay && conToken && v.como != "" {
		req = req.Clone(req.Context())
		req.Header.Set(cabeceraAgente, v.como)
	}
	res, err := o.rt.RoundTrip(req)
	// Aunque falle: no se sabe si llegó.
	if hay && conToken && req.Method != http.MethodGet && req.Method != http.MethodHead {
		v.mu.Lock()
		v.cambio = true
		v.mu.Unlock()
	}
	if err != nil || !hay || !conToken {
		return res, err
	}
	if n, mal := strconv.Atoi(res.Header.Get(cabeceraRecados)); mal == nil && n > 0 {
		v.mu.Lock()
		v.recados = n
		v.mu.Unlock()
	}
	if t, mal := time.Parse(time.RFC3339, res.Header.Get(cabeceraVencimiento)); mal == nil {
		v.mu.Lock()
		defer v.mu.Unlock()
		if v.cuando.IsZero() || t.Before(v.cuando) {
			v.cuando, v.servidor, v.agente = t, req.URL.Scheme+"://"+req.URL.Host, strings.HasPrefix(token, "jh_agt_")
		}
	}
	return res, err
}

func (p *peticion) avisarPorVencer() {
	v := p.porVencer
	if v == nil {
		return
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.cuando.IsZero() || p.yaAvisadoHoy(v.servidor, v.cuando) {
		return
	}
	queda := v.cuando.Sub(p.e.Ahora())
	en := p.tr("menos de un día")
	switch dias := int(queda / (24 * time.Hour)); {
	case dias == 1:
		en = p.tr("1 día")
	case dias > 1:
		en = strconv.Itoa(dias) + p.tr(" días")
	}
	// «token rotar» no sirve aquí: cambia el secreto y conserva el plazo.
	hacer := p.tr("Rótalo en la web (Ajustes → Máquinas y claves → Tokens), que le da otro plazo")
	if v.agente {
		hacer = p.tr("No lo puedes renovar tú: díselo a tu responsable, que lo renueva o te da otro")
	}
	cual := p.tr("el token con el que entraste en ") + linea(v.servidor)
	luego := p.tr("; con el nuevo, «") + terminalid.Nombre + " entrar " + linea(v.servidor) + " --con-token < archivo»."
	if p.fija != nil {
		cual, luego = p.tr("el token de ")+variableToken+" para "+linea(v.servidor), p.tr("; con el nuevo, cambia el secreto de ")+variableToken+"."
	}
	p.avisa(terminalid.Nombre + ": " + cual + p.tr(" vence en ") + en + p.tr(" (el ") + fecha(v.cuando) + "). " + hacer + luego)
}

// archivoAvisados guarda, en la carpeta de la sesión, qué día se avisó del vencimiento de cada servidor. No lleva secretos.
const archivoAvisados = "aviso-vence.json"

// yaAvisadoHoy dice si hoy ya se avisó de este vencimiento y, si no, lo anota. Si no se puede anotar, se avisa igual.
func (p *peticion) yaAvisadoHoy(servidor string, cuando time.Time) bool {
	if p.alm.dir == "" {
		return false
	}
	ruta := filepath.Join(p.alm.dir, archivoAvisados)
	avisados := map[string]string{}
	if datos, err := os.ReadFile(ruta); err == nil {
		_ = json.Unmarshal(datos, &avisados) // si está roto, se rehace
	}
	// Con otro vencimiento (otro token o renovado) se vuelve a avisar.
	clave, hoy := servidor+" "+cuando.UTC().Format(time.RFC3339), p.e.Ahora().Format("2006-01-02")
	if avisados[clave] == hoy {
		return true
	}
	for k, dia := range avisados {
		if dia != hoy {
			delete(avisados, k)
		}
	}
	avisados[clave] = hoy
	if datos, err := json.Marshal(avisados); err == nil && os.MkdirAll(p.alm.dir, 0o700) == nil {
		_ = os.WriteFile(ruta, datos, 0o600)
	}
	return false
}
