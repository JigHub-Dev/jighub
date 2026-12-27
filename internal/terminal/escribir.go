package terminal

// `escribir`: varios archivos (crear, cambiar, borrar) como un solo cambio, sin carpeta de jig (docs/diseno/ESCRIBIR-POR-API.md).
// Se dice antes qué sale de la máquina, y quien escribe nombra cada archivo: no hay comodines ni carpetas enteras.

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"jighub/internal/terminalid"
)

// Los del servidor (internal/escritura y el cuerpo de la API): se comprueban antes de mandar nada.
const (
	maxEscritos      = 200
	maxEscrito       = 8 << 20
	maxCuerpoEscrito = 12 << 20
	maxIdEnvio       = 200
)

// comas parte «a,b» sin huecos.
func comas(s string) []string {
	var out []string
	for _, x := range strings.Split(s, ",") {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

func rutaDeProyecto(ruta string) error {
	if ruta == "." || !fs.ValidPath(ruta) {
		return uso("«" + linea(ruta) + "» no es una ruta del proyecto: va relativa, con «/» y sin «..».")
	}
	return nil
}

// existeEnProyecto dice si en --base hay algo con esa ruta.
func (p *peticion) existeEnProyecto(ruta string) (bool, error) {
	base, err := p.proyecto(0)
	if err != nil {
		return false, err
	}
	q := url.Values{"path": {ruta}, "lines": {"1-1"}, "ref": {strings.TrimPrefix(p.valores["base"], "@")}}
	_, err = p.api(http.MethodGet, base+"/file", q, nil)
	var f *falla
	switch {
	case err == nil, errors.As(err, &f) && f.estado == http.StatusUnprocessableEntity: // está y no se puede enseñar por líneas
		return true, nil
	case errors.As(err, &f) && f.salida == salidaNoExiste:
		return false, nil
	}
	return false, err
}

// archivosDeEscribir lee lo que dicen --poner y --borrar. No deja que viaje el token de la sesión.
func (p *peticion) archivosDeEscribir(secretos []string) ([]archivoSubido, error) {
	poner, borrar := comas(p.valores["poner"]), comas(p.valores["borrar"])
	// Un archivo que se llama con «=» o con «,» se escribe tal cual: lo que existe con ese nombre no se parte.
	hay := func(nombre string) bool {
		info, err := os.Lstat(filepath.FromSlash(nombre))
		return err == nil && info.Mode().IsRegular()
	}
	if todo := p.valores["poner"]; hay(todo) {
		poner = []string{todo}
	}
	// Lo que se borra puede no estar ya en la máquina: también se pregunta al proyecto.
	if todo := p.valores["borrar"]; strings.Contains(todo, ",") && rutaDeProyecto(todo) == nil {
		entero := hay(todo)
		if !entero {
			var err error
			if entero, err = p.existeEnProyecto(todo); err != nil {
				return nil, err
			}
		}
		if entero {
			borrar = []string{todo}
		}
	}
	switch n := len(poner) + len(borrar); {
	case n == 0:
		return nil, uso("Di qué escribir: --poner ruta[=archivo] o --borrar ruta.")
	case n > maxEscritos:
		return nil, uso("Un envío admite hasta " + strconv.Itoa(maxEscritos) + " archivos.")
	}
	var out []archivoSubido
	total := 0
	for _, x := range poner {
		ruta, local, con := strings.Cut(x, "=")
		if con && hay(x) {
			ruta, con = x, false
		}
		if err := rutaDeProyecto(ruta); err != nil {
			return nil, err
		}
		if !con {
			local = filepath.FromSlash(ruta)
		}
		datos, info, err := leerParaSubir(local, maxEscrito)
		if err != nil {
			return nil, err
		}
		if total += len(datos); total > maxEscrito {
			return nil, uso(fmt.Sprintf("Los archivos pesan en total más de %d MiB.", maxEscrito>>20))
		}
		for _, s := range secretos {
			if len(s) >= 8 && bytes.Contains(datos, []byte(s)) {
				return nil, uso("«" + linea(local) + "» lleva el token de tu sesión: no se envía.")
			}
		}
		a := archivoSubido{Path: ruta, Executable: info.Mode()&0o111 != 0}
		if utf8.Valid(datos) && !bytes.ContainsRune(datos, 0) {
			a.Content = string(datos)
		} else {
			a.ContentBase64 = base64.StdEncoding.EncodeToString(datos)
		}
		out = append(out, a)
	}
	for _, ruta := range borrar {
		if err := rutaDeProyecto(ruta); err != nil {
			return nil, err
		}
		out = append(out, archivoSubido{Path: ruta, Delete: true})
	}
	return out, nil
}

type envioArchivo archivoSubido

// MarshalJSON manda `content` también vacío: el servidor pide que cada archivo que se escribe lleve uno de los dos.
func (a envioArchivo) MarshalJSON() ([]byte, error) {
	m := map[string]any{"path": a.Path}
	switch {
	case a.Delete:
		m["delete"] = true
	case a.ContentBase64 != "":
		m["content_base64"] = a.ContentBase64
	default:
		m["content"] = a.Content
	}
	if a.Executable && !a.Delete {
		m["executable"] = true
	}
	return json.Marshal(m)
}

type escrito struct {
	Tx           uint64   `json:"tx"`
	URL          string   `json:"url"`
	Pending      bool     `json:"pending_approval"`
	Next         string   `json:"next"`
	Approval     string   `json:"approval"`
	Proposal     int      `json:"proposal"`
	AlreadyOpen  bool     `json:"already_open"`
	CheckSkipped string   `json:"check_skipped"`
	Warnings     []string `json:"warnings"`
	alEscribir
	ensayoParche
}

// alEscribir es lo que la respuesta de una escritura trae sobre las rutas que tocó (solo a miembros).
type alEscribir struct {
	Notes     []notaEnjambre `json:"notes"`
	MoreNotes int            `json:"more_notes"`
	Intents   []avisoRuta    `json:"intents"`
	TrunkRed  *troncoRojo    `json:"trunk_red"`
	Warnings  []string       `json:"warnings"` // los avisos de [scan] con que entró
}

// troncoRojo es el rojo del tronco que dicen land-status y las escrituras. Advice lo escribe jighub.
type troncoRojo struct {
	Advice string   `json:"advice"`
	Tests  []string `json:"tests"`
}

func (p *peticion) pintaRojo(r *troncoRojo) {
	if r == nil {
		return
	}
	p.di("%s", linea(r.Advice))
	if len(r.Tests) > 0 {
		p.di("  Fallan (lo imprimió el código probado): %s", linea(strings.Join(r.Tests, ", ")))
	}
}

func (p *peticion) avisosAlEscribir(x alEscribir) {
	for _, w := range x.Warnings {
		p.di("Aviso: %s", linea(w))
	}
	p.pintaRojo(x.TrunkRed)
	for _, a := range x.Intents {
		p.di("Avisó que va a tocarla: %s", a.enLinea())
	}
	p.notasDeRuta(x.Notes, x.MoreNotes)
}

func (p *peticion) escribir() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	parche, conParche := p.valores["parche"]
	ver := p.marcas["ver"]
	switch {
	case ver && !conParche:
		return uso("--ver va con --parche.")
	case conParche && (p.valores["poner"] != "" || p.valores["borrar"] != ""):
		return uso("Usa --parche o --poner y --borrar, no los dos.")
	case p.valores["base"] == "" && !conParche:
		return uso("Falta --base: el @N en el que leíste los archivos. Lo dicen «archivo ver», «archivos» y «proyecto descargar».")
	}
	var n uint64
	if v := p.valores["base"]; v != "" {
		if n, err = numero(strings.TrimPrefix(v, "@"), "--base"); err != nil {
			return err
		}
	}
	motivo := p.valores["motivo"]
	if strings.TrimSpace(motivo) == "" && !ver {
		return uso("Falta --motivo.")
	}
	notas := p.valores["notas"]
	if ruta, de := p.valores["notas-de"]; de {
		if _, directo := p.valores["notas"]; directo {
			return uso("Usa --notas o --notas-de, no los dos.")
		}
		var datos []byte
		if ruta == "-" {
			texto, err := p.leerArchivo(ruta, maxTexto)
			if err != nil {
				return err
			}
			datos = []byte(texto)
		} else if datos, _, err = leerParaSubir(ruta, maxTexto); err != nil {
			return err
		}
		notas = string(datos)
	}
	id := p.valores["id"]
	if len(id) > maxIdEnvio || strings.ContainsFunc(id, func(r rune) bool { return r < 0x20 || r > 0x7e }) {
		return uso("--id lleva hasta " + strconv.Itoa(maxIdEnvio) + " caracteres ASCII visibles.")
	}

	s, err := p.sesionVigente("")
	if err != nil {
		return err
	}
	in := map[string]any{"base_tx": n, "motive": motivo}
	var archivos []archivoSubido
	if conParche {
		texto, err := p.parcheParaEnviar(parche, []string{s.Token, s.Refresco})
		if err != nil {
			return err
		}
		in["patch"] = texto
		if ver {
			in["dry_run"] = true
		}
	} else {
		if archivos, err = p.archivosDeEscribir([]string{s.Token, s.Refresco}); err != nil {
			return err
		}
		envio := make([]envioArchivo, len(archivos))
		for i, a := range archivos {
			envio[i] = envioArchivo(a)
		}
		in["files"] = envio
	}
	if notas != "" {
		in["notes"] = notas
	}
	if v := comas(p.valores["permitir-secretos"]); len(v) > 0 {
		in["allow_secrets"] = v
	}
	if p.marcas["borrado-masivo"] {
		in["allow_mass_delete"] = true
	}
	if v := comas(p.valores["reemplazar"]); len(v) > 0 {
		in["replace"] = v
	}
	cuerpo, err := json.Marshal(in)
	if err != nil {
		return err
	}
	if len(cuerpo) > maxCuerpoEscrito {
		return uso(fmt.Sprintf("El envío pasa de %d MiB: repártelo en varios.", maxCuerpoEscrito>>20))
	}
	// Se dice qué sale de la máquina. Va por la salida de errores para no estropear --json.
	for _, a := range archivos {
		que := p.tr("sube")
		if a.Delete {
			que = p.tr("borra")
		}
		fmt.Fprintf(p.err, "%s %s\n", que, linea(a.Path))
	}
	cab := map[string]string{"Content-Type": "application/json"}
	if id != "" {
		cab["Idempotency-Key"] = id
	}
	datos, err := p.enviar(http.MethodPost, base+"/commits", nil, cuerpo, cab)
	if err != nil {
		return conDetalle(err)
	}
	return pintarRespuesta(p, datos, func(x escrito) {
		if x.DryRun {
			p.ensayoDeParche(x)
			return
		}
		switch {
		case x.Proposal > 0:
			if x.AlreadyOpen {
				p.di("Ya estaba abierta con esto mismo: no se abrió otra.")
			}
			p.di("No entró directo: quedó como propuesta #%d. %s", x.Proposal, linea(x.URL))
			p.sigueLaPropuesta(x.Proposal)
		case x.Pending:
			p.di("Retenido por la aprobación %s: entra cuando la aprueben. %s", linea(x.Approval), linea(x.URL))
			if x.Next != "" {
				p.di("%s", linea(x.Next))
			}
		default:
			p.di("Entró @%d. %s", x.Tx, linea(x.URL))
		}
		if x.CheckSkipped != "" {
			p.di("Sin comprobación previa: %s", p.tr(sinCheck(x.CheckSkipped)))
		}
		for _, w := range x.Warnings {
			p.di("Aviso: %s", linea(w))
		}
		p.avisosAlEscribir(x.alEscribir)
	})
}

// sigueLaPropuesta dice qué hacer con la propuesta que salió de una orden que quería escribir: repetirla igual devuelve la misma.
func (p *peticion) sigueLaPropuesta(n int) {
	proyecto := linea(p.args[0])
	p.avisoDeDerivado(proyecto)
	p.sigueMiPropuesta(proyecto, n)
	p.di("Para cambiarla no repitas esta orden con otros cambios: usa %s propuesta version %s %d --de 1 --base @N --poner ruta[=archivo],... con el cambio entero.", terminalid.Nombre, proyecto, n)
}

// conDetalle añade al fallo qué archivos lo causaron.
func conDetalle(err error) error {
	f, ok := err.(*falla)
	if !ok || f.json == nil {
		return err
	}
	type problema struct {
		Path string `json:"path"`
		Why  string `json:"why"`
	}
	var env struct {
		Error struct {
			Details struct {
				Tip       uint64     `json:"tip"`
				Problems  []problema `json:"problems"`
				Conflicts []problema `json:"conflicts"`
				Paths     []string   `json:"paths"`
			} `json:"details"`
		} `json:"error"`
	}
	if json.Unmarshal(f.json, &env) != nil {
		return f
	}
	d := env.Error.Details
	for _, x := range append(d.Problems, d.Conflicts...) {
		donde := ""
		if x.Path != "" { // lo hallado en el motivo, la tarea o las notas no es de ningún archivo
			donde = linea(x.Path) + ": "
		}
		f.msg += "\n  " + donde + linea(x.Why)
	}
	for _, x := range d.Paths {
		f.msg += "\n  " + linea(x)
	}
	if len(d.Paths) > 0 {
		f.msg += "\nSi no son claves, repite con --permitir-secretos y esas rutas (en «restaurar», --con-secretos)."
	}
	// Solo si algo cambió debajo: una ruta imposible también trae la punta y releer no la arregla.
	if d.Tip > 0 && len(d.Conflicts) > 0 {
		f.msg += "\nLa punta del tronco es @" + n10(d.Tip) + ": lee otra vez los archivos y repite con ese --base (en «restaurar», --visto)."
	}
	return f
}

// sinCheck dice en palabras por qué entró sin comprobación previa; un motivo que no conoce sale tal cual.
func sinCheck(motivo string) string {
	switch motivo {
	case "no_check_declared":
		return "el proyecto no declara ningún check en su jig.toml."
	case "host_only":
		return "el servidor de esta instalación no ejecuta código."
	case "server_exec_off":
		return "la ejecución en el servidor está apagada para este proyecto."
	}
	return linea(motivo)
}
