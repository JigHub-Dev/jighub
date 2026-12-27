package terminal

// La prueba de un pedido: qué cambia para quien usa el producto, capturas antes y después, un enlace para probarlo y los @N
// que demuestra. Las capturas son archivos de «Lo que te dejó» (pedido_dejado.go).

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
)

// maxParejas es el tope de capturas de una prueba.
const maxParejas = 10

func ordenesPedidoPrueba() []orden {
	return []orden{
		{ruta: "pedido probar", args: "<org/proyecto> <número|@N>", opts: "(--que TEXTO | --que-de ARCHIVO) [--antes A.png --despues B.png]... [--pie TEXTO]... [--enlace URL] [--cambios 12,13]", n: 2,
			valores: []string{"que", "que-de", "antes", "despues", "pie", "enlace", "cambios"}, repetibles: []string{"antes", "despues", "pie"}, hacer: (*peticion).pedidoProbar,
			ayuda: "Deja la prueba del pedido en una sola orden: qué cambia para quien usa el producto (--que, en Markdown; --que-de la lee de un archivo o,\ncon -, de la entrada), capturas, un enlace para probarlo y los @N que demuestra (sin --cambios, todos los que siguen puestos). Sustituye a\nla que hubiera. Hasta 10 capturas: cada --antes va con el --despues que le sigue; un --despues solo es algo nuevo. El primer --pie es de\nla primera captura, el segundo de la segunda («» si no lleva). Los archivos se dejan en el pedido como con «pedido dejar» (imágenes, 5 MB\ncada una; en un proyecto público, públicas); si dos se llaman igual, se distinguen con -antes y -despues. Con «@N», el pedido automático\nque tiene ese cambio. Pide poder entrar cambios.\nEn un proyecto público, esto lo ve cualquiera.\nEjemplo: jh pedido probar acme/api 7 --que \"El botón de exportar baja un CSV\" --antes antes.png --despues despues.png"},
		{ruta: "pedido prueba", args: "<org/proyecto> <número|@N>", n: 2, hacer: (*peticion).pedidoPrueba,
			ayuda: "La prueba del pedido y cómo está: sin prueba, al día, desactualizada (entraron cambios después) o deshecha."},
		{ruta: "pedido prueba-quitar", args: "<org/proyecto> <número|@N>", n: 2, hacer: (*peticion).pedidoPruebaQuitar,
			ayuda: "Quita la prueba del pedido; sus archivos siguen dejados («pedido quitar»). La quita quien la dejó o quien mantiene el proyecto."},
	}
}

// pruebaRuta es la de la prueba: cuelga del pedido igual que sus archivos.
func (p *peticion) pruebaRuta() (string, error) {
	ruta, err := p.dejadosRuta()
	return strings.TrimSuffix(ruta, "/files") + "/proof", err
}

type capturaEnviada struct {
	Caption string `json:"caption,omitempty"`
	Before  string `json:"before,omitempty"`
	After   string `json:"after"`
}

// capturas empareja --antes, --despues y --pie; Before y After llevan todavía las rutas de esta máquina.
func (p *peticion) capturas() ([]capturaEnviada, error) {
	suelto := uso("Cada --antes va con un --despues detrás.")
	var out []capturaEnviada
	antes := ""
	for _, x := range p.enOrden {
		if x.nombre != "antes" && x.nombre != "despues" {
			continue
		}
		if x.valor == "" || x.valor == "-" {
			return nil, uso("Pasa la ruta de cada captura.")
		}
		ruta := filepath.Clean(x.valor)
		if x.nombre == "despues" {
			out, antes = append(out, capturaEnviada{Before: antes, After: ruta}), ""
			continue
		}
		if antes != "" {
			return nil, suelto
		}
		antes = ruta
	}
	if antes != "" {
		return nil, suelto
	}
	if len(out) > maxParejas {
		return nil, uso("Una prueba lleva como mucho " + strconv.Itoa(maxParejas) + " capturas.")
	}
	pies := p.repetidas["pie"]
	if len(pies) > len(out) {
		return nil, uso("Hay más --pie que capturas: un --antes con su --despues es una sola captura y lleva un solo --pie.")
	}
	for i, pie := range pies {
		out[i].Caption = pie
	}
	return out, nil
}

// leerCapturas lee cada archivo una vez y le pone nombre. Dos rutas distintas con el mismo nombre serían dos versiones de un
// solo archivo del pedido: se distinguen por el lado y, si aún chocan, por el número de la captura. Cambia en `capturas`
// las rutas por esos nombres.
func (p *peticion) leerCapturas(capturas []capturaEnviada) ([]envioDejado, error) {
	type archivo struct {
		ruta, lado string
		captura    int
		contenido  string
	}
	var archivos []archivo
	visto := map[string]bool{}
	veces := map[string]int{}
	for i, c := range capturas {
		for _, a := range []archivo{{ruta: c.Before, lado: "antes", captura: i + 1}, {ruta: c.After, lado: "despues", captura: i + 1}} {
			if a.ruta == "" || visto[a.ruta] {
				continue
			}
			texto, err := p.leerArchivo(a.ruta, maxDejado)
			if err != nil {
				return nil, err
			}
			a.contenido = base64.StdEncoding.EncodeToString([]byte(texto))
			archivos, visto[a.ruta] = append(archivos, a), true
			veces[strings.ToLower(filepath.Base(a.ruta))]++
		}
	}
	usados := map[string]bool{}
	for nombre, n := range veces {
		usados[nombre] = n == 1
	}
	nombres := map[string]string{"": ""}
	var envios []envioDejado
	for _, a := range archivos {
		nombre := filepath.Base(a.ruta)
		if veces[strings.ToLower(nombre)] > 1 {
			ext := filepath.Ext(nombre)
			tallo := strings.TrimSuffix(nombre, ext) + "-" + a.lado
			nombre = tallo + ext
			for k := a.captura; usados[strings.ToLower(nombre)]; k++ {
				nombre = tallo + "-" + strconv.Itoa(k) + ext
			}
			usados[strings.ToLower(nombre)] = true
		}
		nombres[a.ruta] = nombre
		envios = append(envios, envioDejado{nombre, a.contenido})
	}
	for i, c := range capturas {
		capturas[i].Before, capturas[i].After = nombres[c.Before], nombres[c.After]
	}
	return envios, nil
}

func (p *peticion) pedidoProbar() error {
	ruta, err := p.pruebaRuta()
	if err != nil {
		return err
	}
	archivos, err := p.dejadosRuta()
	if err != nil {
		return err
	}
	que, err := p.texto("que", true)
	if err != nil {
		return err
	}
	in := struct {
		What    string           `json:"what"`
		TryURL  string           `json:"try_url,omitempty"`
		Changes []uint64         `json:"changes,omitempty"`
		Shots   []capturaEnviada `json:"shots,omitempty"`
	}{What: que, TryURL: p.valores["enlace"]}
	if v, ok := p.valores["cambios"]; ok {
		if in.Changes, err = listaDeCambios(v); err != nil {
			return err
		}
	}
	if in.Shots, err = p.capturas(); err != nil {
		return err
	}
	envios, err := p.leerCapturas(in.Shots) // todos antes de dejar ninguno
	if err != nil {
		return err
	}
	var dejados []string
	nombres := map[string]string{}
	nota := ""
	for _, e := range envios {
		x, err := p.dejarUno(archivos, e)
		if err != nil {
			return quedaronDejados(err, dejados)
		}
		// El servidor puede haber cambiado el nombre: la prueba nombra el que quedó.
		nombres[e.Name], nota = x.File.Name, x.Note
		dejados = append(dejados, x.File.Name)
	}
	for i, c := range in.Shots {
		in.Shots[i].Before, in.Shots[i].After = nombres[c.Before], nombres[c.After]
	}
	if nota != "" {
		p.diSinJSON("%s", linea(nota))
	}
	return quedaronDejados(hecho(p, http.MethodPost, ruta, nil, in, p.diPrueba), dejados)
}

// quedaronDejados añade al fallo los archivos que ya se habían dejado: siguen en el pedido.
func quedaronDejados(err error, nombres []string) error {
	if err == nil || len(nombres) == 0 {
		return err
	}
	var f *falla
	if !errors.As(err, &f) {
		f = fallo(salidaOtro, err.Error())
	}
	f.msg += "\nQuedaron dejados en el pedido (se quitan con «pedido quitar»): " + linea(strings.Join(nombres, ", "))
	var cuerpo map[string]any
	if json.Unmarshal(f.json, &cuerpo) == nil && cuerpo != nil {
		cuerpo["left_files"] = nombres
		f.json, _ = json.Marshal(cuerpo)
	}
	return f
}

type archivoDePrueba struct {
	Name string `json:"name"`
	Rev  int    `json:"rev"`
	URL  string `json:"url"`
	Gone bool   `json:"gone"`
}

type pruebaDelPedido struct {
	State  string `json:"state"`
	Rev    int    `json:"rev"`
	What   string `json:"what"`
	TryURL string `json:"try_url"`
	Shots  []struct {
		Caption string           `json:"caption"`
		Before  *archivoDePrueba `json:"before"`
		After   *archivoDePrueba `json:"after"`
		Same    bool             `json:"same"`
	} `json:"shots"`
	Changes  []uint64 `json:"changes"`
	Missing  []uint64 `json:"missing"`
	Reverted []uint64 `json:"reverted"`
	By       string   `json:"by"`
	Agent    bool     `json:"agent"`
	At       string   `json:"at"`
}

func arrobas(n []uint64) string {
	s := make([]string, len(n))
	for i, x := range n {
		s[i] = "@" + n10(x)
	}
	return strings.Join(s, ", ")
}

func (p *peticion) diCaptura(lado string, f *archivoDePrueba) {
	switch {
	case f == nil:
	case f.Gone || f.URL == "": // de una quitada no llega dirección
		p.di("  %s: %s (lo quitaron)", lado, linea(f.Name))
	default:
		p.di("  %s: %s · versión %d · %s", lado, linea(f.Name), f.Rev, linea(f.URL))
	}
}

func (p *peticion) estadoDePrueba(x pruebaDelPedido) string {
	switch {
	case x.State == "current" && len(x.Changes) == 0:
		return p.tr("sin nada del pedido en el tronco")
	case x.State == "current":
		return p.tr("al día")
	case x.State == "outdated":
		return fmt.Sprintf(p.tr("desactualizada: entraron %s después"), arrobas(x.Missing))
	case x.State == "reverted":
		return p.tr("deshecha")
	case x.State == "none":
		return p.tr("sin prueba (se deja con «pedido probar»)")
	}
	return linea(x.State)
}

// diEstadoDePrueba dice en «pedido ver» cómo está la prueba. Si no se puede leer, el pedido sale sin esa línea.
func (p *peticion) diEstadoDePrueba(ruta string) {
	datos, err := p.api(http.MethodGet, ruta+"/proof", nil, nil)
	var x pruebaDelPedido
	if err != nil || json.Unmarshal(datos, &x) != nil || x.State == "" {
		return
	}
	p.di("Prueba: %s", p.estadoDePrueba(x))
}

func (p *peticion) diPrueba(x pruebaDelPedido) {
	if x.State == "none" {
		p.di("Sin prueba. Se deja con «pedido probar».")
		return
	}
	estado := p.estadoDePrueba(x)
	quien := linea(x.By)
	if x.Agent {
		quien += p.tr(" (agente)")
	}
	p.di("Prueba %s", estado)
	p.di("%s", partes(p.tr("versión ")+strconv.Itoa(x.Rev), quien, linea(x.At)))
	p.cuerpo(x.What)
	if len(x.Changes) > 0 {
		p.di("Demuestra: %s", arrobas(x.Changes))
	}
	if len(x.Reverted) > 0 {
		p.di("Deshechos: %s", arrobas(x.Reverted))
	}
	antes, despues, nuevo := "antes", "después", "nuevo"
	if p.ingles {
		antes, despues, nuevo = "before", "after", "new"
	}
	for i, s := range x.Shots {
		p.di("%s", partes(p.tr("Captura ")+strconv.Itoa(i+1), linea(s.Caption)))
		if s.Before == nil {
			p.diCaptura(nuevo, s.After)
			continue
		}
		p.diCaptura(antes, s.Before)
		p.diCaptura(despues, s.After)
		if s.Same {
			p.di("  Las dos capturas son iguales.")
		}
	}
	if x.TryURL != "" {
		p.di("Probar: %s", linea(x.TryURL))
	}
}

func (p *peticion) pedidoPrueba() error {
	ruta, err := p.pruebaRuta()
	if err != nil {
		return err
	}
	return leer(p, ruta, nil, p.diPrueba)
}

func (p *peticion) pedidoPruebaQuitar() error {
	ruta, err := p.pruebaRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta, nil, nil, func(struct{}) { p.di("Prueba quitada.") })
}
