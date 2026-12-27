package terminal

// Deshacer un pedido entero: POST …/undos y sus subrutas. Sin --confirmar solo dice qué pasaría.

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

var estadoDeshacer = map[string]string{
	"preview": "Vista previa (no se escribió nada)", "running": "En marcha", "waiting": "PARADO: espera una aprobación",
	"stopped": "PARADO a medias", "done": "Hecho entero", "redone": "Rehecho",
}

var porqueDelPedido = map[string]string{"fixes": "lo arregla", "task": "su tarea de jig lo nombra", "redo": "deshecho", "auto": "de la misma conversación"}

type pedidoRespuesta struct {
	ID     string `json:"id"`
	Source struct {
		Kind string `json:"kind"`
		Ref  string `json:"ref"`
	} `json:"source"`
	Motive  string            `json:"motive"`
	Omitted []uint64          `json:"omitted"`
	State   string            `json:"state"`
	Total   int               `json:"total"`
	Undone  int               `json:"undone"`
	Left    int               `json:"left"`
	Files   int               `json:"files"`
	Retry   bool              `json:"retry"`
	Changes []pasoReversion   `json:"changes"`
	Why     map[string]string `json:"why"`
	Steps   []struct {
		Tx    uint64 `json:"tx"`
		State string `json:"state"`
		NewTx uint64 `json:"new_tx"`
	} `json:"steps"`
	Others []struct {
		Tx     uint64   `json:"tx"`
		Agent  string   `json:"agent"`
		Motive string   `json:"motive"`
		Paths  []string `json:"paths"`
	} `json:"others"`
	Outside []struct {
		Project string   `json:"project"`
		Txs     []uint64 `json:"txs"`
	} `json:"outside"`
	Meanwhile []uint64 `json:"meanwhile"`
	Shared    []uint64 `json:"shared"`
	Blocker   string   `json:"blocker"`
	Seen      string   `json:"seen"`
	Stopped   *struct {
		Tx  uint64 `json:"tx"`
		Why string `json:"why"`
	} `json:"stopped"`
}

// origenPedido dice qué pedido es: «pedido #3», «tarea "…"».
func origenPedido(kind, ref string) string {
	switch kind {
	case "issue":
		return "pedido #" + linea(ref)
	case "task":
		return "tarea «" + linea(ref) + "»"
	case "redo":
		return "rehacer de " + linea(ref)
	}
	return "pedido " + linea(ref)
}

// atascados son los @N de la vista previa que no dejan confirmar: los que chocan y los que desde aquí no se revierten.
func atascados(x pedidoRespuesta) []uint64 {
	var out []uint64
	for _, c := range x.Changes {
		if c.State == "refused" || c.State == "revert" && len(c.Conflicts) > 0 {
			out = append(out, c.Tx)
		}
	}
	return out
}

// paraOmitir escribe los @N como los lee --omitir, sin espacios.
func paraOmitir(txs []uint64) string {
	out := make([]string, len(txs))
	for i, tx := range txs {
		out[i] = "@" + n10(tx)
	}
	return strings.Join(out, ",")
}

func (p *peticion) pintaPedido(x pedidoRespuesta) {
	p.di("%s. Cambios: %d, deshechos: %d, por deshacer: %d.", p.tr(estadoDeshacer[x.State]), x.Total, x.Undone, x.Left)
	if x.Files > 0 {
		p.di("Archivos que se tocan: %d.", x.Files)
	}
	if x.ID != "" {
		p.di("id: %s (%s)", linea(x.ID), origenPedido(x.Source.Kind, x.Source.Ref))
	}
	if x.Stopped != nil {
		en := ""
		if x.Stopped.Tx != 0 {
			en = p.tr(" en @") + n10(x.Stopped.Tx)
		}
		p.di("Se paró%s: %s", en, linea(x.Stopped.Why))
	}
	if len(x.Omitted) > 0 {
		p.di("Se dejan como están (--omitir): %s", paraOmitir(x.Omitted))
	}
	for _, c := range x.Changes {
		if w := p.tr(porqueDelPedido[x.Why[n10(c.Tx)]]); w != "" {
			c.Motive += " (" + w + ")"
		}
		c.Later = nil // lo de otros va junto, abajo
		p.pintaPaso(c)
	}
	if len(x.Changes) == 0 {
		for _, c := range x.Steps {
			nuevo := ""
			if c.NewTx != 0 {
				nuevo = p.tr(" revertido con @") + n10(c.NewTx)
			}
			p.di("@%d [%s]%s", c.Tx, p.enClaro(c.State), nuevo)
		}
	}
	if len(x.Others) > 0 {
		p.di("Cambios posteriores de otros en los mismos archivos (se conservan): %d", len(x.Others))
		for _, l := range x.Others {
			p.di("  @%d de %s: %s (%s)", l.Tx, linea(l.Agent), p.motivoCorto(l.Motive), linea(strings.Join(l.Paths, ", ")))
		}
	}
	if len(x.Shared) > 0 {
		p.di("Además arreglan issues de fuera del pedido (deshacerlos les alcanza): %d cambios, el primero @%d.", len(x.Shared), x.Shared[0])
	}
	for _, o := range x.Outside {
		p.di("En %s entraron %d cambios del pedido: aquí NO se deshacen.", linea(o.Project), len(o.Txs))
	}
	if len(x.Meanwhile) > 0 {
		p.di("Entraron mientras tanto y se conservaron: %d cambios.", len(x.Meanwhile))
	}
}

// pedidoPide manda la petición y pinta la respuesta.
func (p *peticion) pedidoPide(metodo, ruta string, cuerpo any) (pedidoRespuesta, []byte, error) {
	var out pedidoRespuesta
	datos, err := p.api(metodo, ruta, nil, cuerpo)
	if err != nil {
		return out, nil, err
	}
	if err := json.Unmarshal(datos, &out); err != nil {
		return out, datos, fallo(salidaServidor, "El servidor contestó algo que no se entiende.")
	}
	return out, datos, nil
}

// pedidoCorre sigue mientras solo falte tiempo y avance, y dice cómo quedó. Sale con error si no quedó hecho.
func (p *peticion) pedidoCorre(base string, x pedidoRespuesta, datos []byte) error {
	for x.Retry {
		before := x.Undone
		next, nextData, err := p.pedidoPide(http.MethodPost, base+"/undos/"+url.PathEscape(x.ID)+"/continue", map[string]any{})
		if err != nil {
			return err
		}
		x, datos = next, nextData
		if x.Undone <= before {
			break
		}
	}
	if err := pintarRespuesta(p, datos, func(last pedidoRespuesta) {
		p.pintaPedido(last)
		switch last.State {
		case "done":
			// Rehacer un rehacer no se puede: ahí no se ofrece.
			if last.Source.Kind != "redo" {
				p.di("Para devolver lo quitado: jh pedido rehacer %s %s", linea(p.args[0]), linea(last.ID))
			}
		case "stopped", "waiting":
			p.di("No está hecho. Cuando se arregle lo que lo paró: jh pedido seguir %s %s", linea(p.args[0]), linea(last.ID))
		}
	}); err != nil {
		return err
	}
	if x.State != "done" {
		return fallo(salidaRechazo, "El pedido no quedó deshecho entero.")
	}
	return nil
}

// pedidoEnsayoOConfirmar es lo común de deshacer y rehacer. orden es la orden sin --omitir; omit, lo que ya se deja fuera.
func (p *peticion) pedidoEnsayoOConfirmar(base, ruta string, cuerpo map[string]any, orden string, omit []uint64) error {
	completa := orden
	if len(omit) > 0 {
		completa += " --omitir " + paraOmitir(omit)
	}
	confirmar, motivo, visto := p.marcas["confirmar"], strings.TrimSpace(p.valores["motivo"]), strings.TrimSpace(p.valores["visto"])
	if confirmar && (motivo == "" || visto == "") {
		return uso("Con --confirmar van --motivo y --visto: corre antes la orden sin --confirmar y lee qué pasaría.")
	}
	masivo := p.marcas["borrado-masivo"]
	if !confirmar && (motivo != "" || visto != "" || masivo) {
		return uso("--motivo, --visto y --borrado-masivo solo valen con --confirmar.")
	}
	cuerpo["dry_run"] = !confirmar
	if confirmar {
		cuerpo["motive"], cuerpo["seen"] = motivo, visto
		if masivo {
			cuerpo["allow_mass_delete"] = true
		}
	}
	x, datos, err := p.pedidoPide(http.MethodPost, ruta, cuerpo)
	if err != nil {
		return err
	}
	if confirmar {
		return p.pedidoCorre(base, x, datos)
	}
	return pintarRespuesta(p, datos, func(x pedidoRespuesta) {
		p.pintaPedido(x)
		if x.ID != "" {
			p.di("Hay un deshacer a medias: para seguir con lo confirmado, jh pedido seguir %s %s. Confirmar esta vista lo retoma.", linea(p.args[0]), linea(x.ID))
		}
		frenados := 0
		for _, c := range x.Changes {
			frenados += c.MassDeleteFiles
		}
		switch {
		case x.Blocker != "":
			p.di("No se puede confirmar: %s", linea(x.Blocker))
			// Dejar fuera lo que choca solo sirve si queda algo más que deshacer, y rehacer no deja nada fuera.
			if stuck := atascados(x); len(stuck) > 0 && x.Left > len(stuck) && x.Source.Kind != "redo" {
				p.di("Para verlo sin eso: %s --omitir %s", orden, paraOmitir(append(slices.Clone(omit), stuck...)))
			}
		case frenados > 0:
			p.di("Borra %d archivos y jig lo frena por grande. Si es a propósito: %s --confirmar --motivo \"…\" --visto %s --borrado-masivo", frenados, completa, linea(x.Seen))
		default:
			p.di("Para confirmar: %s --confirmar --motivo \"…\" --visto %s", completa, linea(x.Seen))
		}
	})
}

func (p *peticion) pedidoDeshacer() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	tarea := strings.TrimSpace(p.valores["tarea"])
	if (len(p.args) > 1) == (tarea != "") {
		return uso("Di el pedido con su número de issue o con --tarea, uno de los dos.")
	}
	cuerpo := map[string]any{}
	orden := "jh pedido deshacer " + linea(p.args[0])
	if tarea != "" {
		cuerpo["task"], orden = tarea, orden+" --tarea "+strconv.Quote(linea(tarea))
	} else {
		n, err := strconv.Atoi(strings.TrimPrefix(p.args[1], "#"))
		if err != nil || n <= 0 {
			return uso("El pedido es el número de su issue, por ejemplo 12.")
		}
		cuerpo["issue"], orden = n, orden+" "+strconv.Itoa(n)
	}
	var omit []uint64
	if fuera := p.valores["omitir"]; fuera != "" {
		for _, f := range strings.FieldsFunc(fuera, func(r rune) bool { return r == ' ' || r == ',' }) {
			n, err := strconv.ParseUint(strings.TrimPrefix(f, "@"), 10, 64)
			if err != nil {
				return uso("--omitir son @N separados por comas, sin rangos.")
			}
			omit = append(omit, n)
		}
		cuerpo["omit"] = omit
	}
	return p.pedidoEnsayoOConfirmar(base, base+"/undos", cuerpo, orden, omit)
}

func (p *peticion) pedidoRehacer() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	ruta := base + "/undos/" + url.PathEscape(p.args[1]) + "/redo"
	return p.pedidoEnsayoOConfirmar(base, ruta, map[string]any{}, "jh pedido rehacer "+linea(p.args[0])+" "+linea(p.args[1]), nil)
}

func (p *peticion) pedidoSeguir() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	x, datos, err := p.pedidoPide(http.MethodPost, base+"/undos/"+url.PathEscape(p.args[1])+"/continue", map[string]any{})
	if err != nil {
		return err
	}
	return p.pedidoCorre(base, x, datos)
}

func (p *peticion) pedidoEstado() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	if len(p.args) > 1 {
		datos, err := p.api(http.MethodGet, base+"/undos/"+url.PathEscape(p.args[1]), nil, nil)
		if err != nil {
			return err
		}
		return pintarRespuesta(p, datos, func(x pedidoRespuesta) {
			p.pintaPedido(x)
			if x.State == "stopped" || x.State == "waiting" {
				p.di("Cuando se arregle lo que lo paró: jh pedido seguir %s %s", linea(p.args[0]), linea(x.ID))
			}
		})
	}
	datos, err := p.api(http.MethodGet, base+"/undos", nil, nil)
	if err != nil {
		return err
	}
	return pintarRespuesta(p, datos, func(x struct {
		Undos []pedidoRespuesta `json:"undos"`
	}) {
		for _, u := range x.Undos {
			p.di("%s  %s: %d de %d deshechos, %s: %s", linea(u.ID), p.tr(estadoDeshacer[u.State]), u.Undone, u.Total, origenPedido(u.Source.Kind, u.Source.Ref), p.motivoCorto(u.Motive))
		}
		if len(x.Undos) == 0 {
			p.di("No se ha deshecho ningún pedido.")
		}
	})
}
