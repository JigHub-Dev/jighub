package terminal

// `escribir`: varios archivos (crear, cambiar, borrar) como un solo cambio, sin carpeta de jig (docs/diseno/ESCRIBIR-POR-API.md).
// Se dice antes qué sale de la máquina, y quien escribe nombra cada archivo: no hay comodines ni carpetas enteras.

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"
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

// archivosDeEscribir lee lo que dicen --poner y --borrar. No deja que viaje el token de la sesión.
func (p *peticion) archivosDeEscribir(secretos []string) ([]archivoSubido, error) {
	poner, borrar := comas(p.valores["poner"]), comas(p.valores["borrar"])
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
	Approval     string   `json:"approval"`
	Proposal     int      `json:"proposal"`
	CheckSkipped string   `json:"check_skipped"`
	Warnings     []string `json:"warnings"`
}

func (p *peticion) escribir() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	n, err := numero(strings.TrimPrefix(p.valores["base"], "@"), "--base")
	if err != nil {
		return err
	}
	motivo := p.valores["motivo"]
	if strings.TrimSpace(motivo) == "" {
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
	archivos, err := p.archivosDeEscribir([]string{s.Token, s.Refresco})
	if err != nil {
		return err
	}
	envio := make([]envioArchivo, len(archivos))
	for i, a := range archivos {
		envio[i] = envioArchivo(a)
	}
	in := map[string]any{"base_tx": n, "motive": motivo, "files": envio}
	if notas != "" {
		in["notes"] = notas
	}
	if v := comas(p.valores["permitir-secretos"]); len(v) > 0 {
		in["allow_secrets"] = v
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
		que := "sube"
		if a.Delete {
			que = "borra"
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
		switch {
		case x.Proposal > 0:
			p.di("No entró directo: quedó como propuesta #%d. %s", x.Proposal, linea(x.URL))
		case x.Pending:
			p.di("Retenido por la aprobación %s: entra cuando la aprueben. %s", linea(x.Approval), linea(x.URL))
		default:
			p.di("Entró @%d. %s", x.Tx, linea(x.URL))
		}
		if x.CheckSkipped != "" {
			p.di("Sin comprobación previa: %s", linea(x.CheckSkipped))
		}
		for _, w := range x.Warnings {
			p.di("Aviso: %s", linea(w))
		}
	})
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
		f.msg += "\n  " + linea(x.Path) + ": " + linea(x.Why)
	}
	for _, x := range d.Paths {
		f.msg += "\n  " + linea(x)
	}
	if len(d.Paths) > 0 {
		f.msg += "\nSi no son claves, repite con --permitir-secretos y esas rutas."
	}
	if d.Tip > 0 {
		f.msg += "\nLa punta del tronco es @" + n10(d.Tip) + ": lee otra vez los archivos y repite con ese --base."
	}
	return f
}
