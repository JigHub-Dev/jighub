package terminal

// «proponer»: desde una carpeta de jig de un derivado, proponer al original lo que ya entró en él. El derivado, el tronco y el
// destino se deducen. Lo que diga la carpeta (su proyecto de jig y su tronco) solo sirve para preguntar: qué derivados valen,
// a dónde van y con qué rango lo dice el servidor (GET /api/v1/proposal-sources), que vuelve a comprobarlo todo al enviar.

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/terminalid"
)

type origenPosible struct {
	Source         string `json:"source"`
	Destination    string `json:"destination"`
	Trunk          string `json:"trunk"`
	From           uint64 `json:"from"`
	To             uint64 `json:"to"`
	ConfirmPrivate bool   `json:"confirm_private"`
}

// carpetaDeDerivado pone en q el proyecto de jig y el tronco de la carpeta, y avisa de lo que tiene sin entrar.
func (p *peticion) carpetaDeDerivado(q url.Values) error {
	dir := p.valores["carpeta"]
	if dir == "" {
		dir = "."
	}
	var estado struct {
		Project   string `json:"project"`
		TrunkName string `json:"trunk_name"`
	}
	if err := p.preguntarJig(dir, &estado, "status"); err != nil {
		return err
	}
	if estado.Project == "" {
		return uso("jig no dijo de qué proyecto es esa carpeta: di --derivado organización/proyecto.")
	}
	q.Set("jig_project", estado.Project)
	if p.valores["tronco"] == "" && estado.TrunkName != "" && estado.TrunkName != "principal" {
		q.Set("trunk", estado.TrunkName)
	}
	var diff struct {
		Files []json.RawMessage `json:"files"`
	}
	// Es solo un aviso: si jig no sabe decirlo, se sigue.
	if p.preguntarJig(dir, &diff, "diff", "--stat") == nil && len(diff.Files) > 0 {
		fmt.Fprintf(p.err, p.tr("Aviso: la carpeta tiene %d archivos sin entrar y no van en la propuesta: sale de lo que ya entró con «jig land».\n"), len(diff.Files))
	}
	return nil
}

func (p *peticion) elegirOrigen(q url.Values) (origenPosible, error) {
	var nada origenPosible
	datos, err := p.api(http.MethodGet, "/api/v1/proposal-sources", q, nil)
	if err != nil {
		return nada, err
	}
	var r struct {
		Sources []origenPosible `json:"sources"`
	}
	if json.Unmarshal(datos, &r) != nil {
		return nada, fallo(salidaServidor, "El servidor contestó algo que no se entiende.")
	}
	var valen []origenPosible
	for _, o := range r.Sources {
		if a := p.valores["a"]; a == "" || a == o.Destination {
			valen = append(valen, o)
		}
	}
	switch len(valen) {
	case 0:
		aviso := p.tr("No hay ningún derivado desde el que puedas proponer con eso: tiene que ser un derivado en el que puedas entrar cambios, y tu token\ntiene que poder leerlo y proponer en el original.")
		// Con --derivado ya dijo cuál: el problema es ese, no que le falte uno.
		if p.valores["derivado"] == "" && len(r.Sources) == 0 {
			original := p.valores["a"]
			if !reProyecto.MatchString(original) {
				original = "<org/proyecto>"
			}
			aviso += p.tr("\nSi todavía no tienes uno: ") + terminalid.Nombre + p.tr(" proyecto derivar ") + original + p.tr(" <organización>/<nombre>. Trabaja en él, entra con «jig land» y vuelve a proponer.")
		}
		return nada, fallo(salidaNoExiste, aviso)
	case 1:
		if o := valen[0]; reProyecto.MatchString(o.Source) && reProyecto.MatchString(o.Destination) {
			return o, nil
		}
		return nada, fallo(salidaServidor, "El servidor contestó algo que no se entiende.")
	}
	var cuales []string
	for _, o := range valen {
		cuales = append(cuales, "--derivado "+linea(o.Source)+p.tr(" (va a ")+linea(o.Destination)+")")
	}
	return nada, uso("Hay más de un derivado posible. Di cuál:\n" + strings.Join(cuales, "\n"))
}

func (p *peticion) proponer() error {
	var version, propuestaN uint64
	var err error
	if v, ok := p.valores["propuesta"]; ok {
		if propuestaN, err = numero(strings.TrimPrefix(v, "#"), "--propuesta"); err != nil {
			return err
		}
		// Como en «propuesta version»: la versión de la que partes la dices tú.
		if p.valores["de"] == "" {
			return uso("Falta --de: la versión de la que partiste (la ves con «propuesta ver»).")
		}
		if version, err = numero(p.valores["de"], "--de"); err != nil {
			return err
		}
		if p.valores["plantilla"] != "" || p.marcas["borrador"] {
			return uso("--plantilla y --borrador solo valen al abrir una propuesta.")
		}
	} else if p.valores["de"] != "" || p.valores["nota"] != "" {
		return uso("--de y --nota van con --propuesta, para subir otra versión.")
	}
	texto, err := p.texto("texto", false)
	if err != nil {
		return err
	}

	q := url.Values{}
	if d := p.valores["derivado"]; d != "" {
		if !reProyecto.MatchString(d) {
			return uso("--derivado se escribe organización/proyecto.")
		}
		q.Set("source", d)
	}
	// Con --derivado y sin --carpeta no hace falta ninguna carpeta.
	if p.valores["derivado"] == "" || p.valores["carpeta"] != "" {
		if err := p.carpetaDeDerivado(q); err != nil {
			return err
		}
	}
	if t := p.valores["tronco"]; t != "" {
		q.Set("trunk", t)
	}
	if propuestaN > 0 {
		q.Set("proposal", strconv.FormatUint(propuestaN, 10))
	}
	o, err := p.elegirOrigen(q)
	if err != nil {
		return err
	}
	for nombre, en := range map[string]*uint64{"desde": &o.From, "hasta": &o.To} {
		if v := p.valores[nombre]; v != "" {
			if *en, err = numero(strings.TrimPrefix(v, "@"), "--"+nombre); err != nil {
				return err
			}
		}
	}
	tronco := o.Trunk
	if tronco == "" {
		tronco = "principal"
	}
	// Antes de preguntar nada: un destino que solo recibe no admite propuestas nuevas ni versiones.
	if org, nombre, _ := strings.Cut(o.Destination, "/"); p.soloRecibe("/api/v1/projects/" + url.PathEscape(org) + "/" + url.PathEscape(nombre)) {
		return fallo(salidaRechazo, "No se envió nada. "+authz.ReceiveOnlyProposalPhrase)
	}
	fmt.Fprintf(p.err, p.tr("De %s (%s) @%d..@%d a %s.\n"), linea(o.Source), linea(tronco), o.From, o.To, linea(o.Destination))

	// Solo se pregunta con una terminal delante; sin ella todo va por banderas.
	lector := bufio.NewReader(io.LimitReader(p.e.Entrada, maxTexto))
	preguntar := func(que string) (string, error) {
		fmt.Fprint(p.err, que)
		s, err := lector.ReadString('\n')
		if err != nil && s == "" {
			return "", uso("No llegó ninguna respuesta: no se envió nada.")
		}
		return strings.TrimSpace(s), nil
	}
	titulo := p.valores["titulo"]
	if titulo == "" && propuestaN == 0 {
		if !p.e.EntradaEsTerminal {
			return uso("Falta --titulo.")
		}
		if titulo, err = preguntar(p.tr("Título: ")); err != nil {
			return uso("Falta --titulo. No se envió nada.")
		}
		if titulo == "" {
			return uso("Sin título no se abre nada.")
		}
		_, directo := p.valores["texto"]
		if _, deArchivo := p.valores["texto-de"]; !directo && !deArchivo && p.valores["plantilla"] == "" {
			if texto, err = preguntar(p.tr("Texto (una línea; vacío, ninguno): ")); err != nil {
				return err
			}
		}
	}
	confirma := p.marcas["publicar-privado"]
	if o.ConfirmPrivate && !confirma {
		aviso := linea(o.Source) + p.tr(" no es público: quien lea la propuesta verá los archivos que propongas, como quedarían, y nada más del derivado.")
		comoSi := aviso + p.tr("\nSi es lo que quieres, repite con --publicar-privado. No se envió nada.")
		if !p.e.EntradaEsTerminal {
			return uso(comoSi)
		}
		respuesta, err := preguntar(aviso + p.tr("\n¿Enviar? [s/N] "))
		if err != nil { // /dev/null pasa por terminal: quien corre sin nadie delante necesita la opción
			return uso("Sin respuesta: si es lo que quieres, repite con --publicar-privado. No se envió nada.")
		}
		if r := strings.ToLower(respuesta); r != "s" && r != "si" && r != "sí" && !(p.ingles && (r == "y" || r == "yes")) {
			return uso("No se envió nada.")
		}
		confirma = true
	}

	in := map[string]any{"title": titulo, "body": texto, "source": map[string]any{
		"project": o.Source, "trunk": o.Trunk, "from": o.From, "to": o.To, "confirm_private": confirma,
	}}
	if v := comas(p.valores["permitir-secretos"]); len(v) > 0 {
		in["allow_secrets"] = v
	}
	org, nombre, _ := strings.Cut(o.Destination, "/")
	ruta := "/api/v1/projects/" + url.PathEscape(org) + "/" + url.PathEscape(nombre) + "/proposals"
	if propuestaN > 0 {
		in["version"], in["note"] = version, p.valores["nota"]
		return hecho(p, http.MethodPost, ruta+"/"+strconv.FormatUint(propuestaN, 10)+"/versions", nil, in, func(x propuesta) {
			p.di("Subida la versión %d de la propuesta #%d: %s", x.Version, x.Number, linea(x.URL))
			p.yaNoToca(x)
		})
	}
	in["draft"] = p.marcas["borrador"]
	if v := p.valores["plantilla"]; v != "" {
		in["template"] = v
	}
	return hecho(p, http.MethodPost, ruta, nil, in, func(x propuesta) {
		if x.AlreadyOpen {
			p.di("Ya estaba abierta la propuesta #%d, versión %d, con esto mismo: no se abrió otra. %s", x.Number, x.Version, linea(x.URL))
			p.sigueMiPropuesta(linea(o.Destination), x.Number)
			return
		}
		p.di("Abierta la propuesta #%d, versión %d: %s", x.Number, x.Version, linea(x.URL))
		p.sigueMiPropuesta(linea(o.Destination), x.Number)
		defer p.paraDeshacer("propuesta cerrar", o.Destination, strconv.Itoa(x.Number))
		// Sin --publicar-privado, en un derivado que no es público la orden tal cual no envía nada.
		otra := terminalid.NextVersion(linea(o.Source), linea(o.Trunk), x.Number, x.Version, o.ConfirmPrivate)
		p.di("Si piden cambios, entra lo corregido en tu derivado y sube otra versión; sin --propuesta no se sube:\n  %s", otra)
	})
}
