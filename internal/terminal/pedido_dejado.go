package terminal

// «Lo que te dejó»: los archivos dejados en un pedido.

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// maxDejado es el tope de cada archivo que se deja.
const maxDejado = 5 << 20

func ordenesPedidoDejado() []orden {
	return []orden{
		{ruta: "pedido dejar", args: "<org/proyecto> <número|@N> <archivo>…", n: 3, mas: 19, hacer: (*peticion).pedidoDejar,
			ayuda: "Deja en el pedido el resultado al terminar: un texto, una tabla, una captura o un archivo (5 MB cada uno). En un proyecto público es\npúblico: cualquiera puede leerlo. El nombre es el del archivo; con el mismo en el mismo pedido es una versión nueva. Con «@N», el pedido\nautomático que tiene ese cambio. Pide poder entrar cambios."},
		{ruta: "pedido dejado", args: "<org/proyecto> <número|@N>", n: 2, hacer: (*peticion).pedidoDejado,
			ayuda: "Lo que te dejaron en el pedido: nombre, tamaño, versión y quién."},
		{ruta: "pedido leer", args: "<org/proyecto> <número|@N> <nombre>", opts: "[--rev N] [-o ARCHIVO]", n: 3, valores: []string{"rev", "o"}, hacer: (*peticion).pedidoLeer,
			ayuda: "Un archivo dejado en el pedido; con --rev, una versión anterior. Con -o lo guarda en un archivo nuevo (no pisa nada), que es lo que hace\nfalta si no es texto."},
		{ruta: "pedido quitar", args: "<org/proyecto> <número|@N> <nombre>", n: 3, hacer: (*peticion).pedidoQuitar,
			ayuda: "Quita un archivo del pedido: lo quita quien lo dejó o quien mantiene el proyecto. Lo que quita un agente se puede volver a dejar; lo que\nquita una persona se borra con sus versiones."},
	}
}

type archivoDejado struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	Bytes   int64  `json:"bytes"`
	Rev     int    `json:"rev"`
	By      string `json:"by"`
	Updated string `json:"updated_at"`
	URL     string `json:"url"`
}

func (p *peticion) diDejado(f archivoDejado) {
	p.di("%s · %d bytes · versión %d · %s · %s · %s", linea(f.Name), f.Bytes, f.Rev, linea(f.By), linea(f.Updated), linea(f.URL))
}

// dejadosRuta es la de los archivos del pedido: el de un issue o, con «@N», el automático que tiene ese cambio.
func (p *peticion) dejadosRuta() (string, error) {
	base, err := p.proyecto(0)
	if err != nil {
		return "", err
	}
	if v, es := strings.CutPrefix(p.args[1], "@"); es {
		n, err := numero(v, "@N")
		return base + "/auto-requests/" + strconv.FormatUint(n, 10) + "/files", err
	}
	n, err := p.numeroArg(1)
	return base + "/requests/" + n + "/files", err
}

// dejadoRuta busca por su nombre un archivo del pedido y da su ruta.
func (p *peticion) dejadoRuta() (string, error) {
	lista, err := p.dejadosRuta()
	if err != nil {
		return "", err
	}
	base, err := p.proyecto(0)
	if err != nil {
		return "", err
	}
	datos, err := p.api(http.MethodGet, lista, nil, nil)
	if err != nil {
		return "", err
	}
	var x struct {
		Files []archivoDejado `json:"files"`
	}
	if json.Unmarshal(datos, &x) != nil {
		return "", fallo(salidaServidor, "El servidor contestó algo que no se entiende.")
	}
	i := slices.IndexFunc(x.Files, func(f archivoDejado) bool { return strings.EqualFold(f.Name, p.args[2]) })
	if i < 0 {
		return "", fallo(salidaNoExiste, "No hay un archivo con ese nombre en el pedido (mira «pedido dejado»).")
	}
	return base + "/request-files/" + url.PathEscape(x.Files[i].ID), nil
}

type envioDejado struct {
	Name    string `json:"name"`
	Content string `json:"content_base64"`
}

type respuestaDejado struct {
	File   archivoDejado `json:"file"`
	Public bool          `json:"public"`
	Note   string        `json:"note"`
}

// dejarUno deja un archivo en el pedido y, sin --json, lo dice.
func (p *peticion) dejarUno(ruta string, e envioDejado) (respuestaDejado, error) {
	var x respuestaDejado
	datos, err := p.api(http.MethodPost, ruta, nil, e)
	if err != nil {
		return x, err
	}
	if json.Unmarshal(datos, &x) != nil {
		return x, fallo(salidaServidor, "El servidor contestó algo que no se entiende.")
	}
	p.diSinJSON("Dejado %s (versión %d): %s", linea(x.File.Name), x.File.Rev, linea(x.File.URL))
	return x, nil
}

func (p *peticion) pedidoDejar() error {
	ruta, err := p.dejadosRuta()
	if err != nil {
		return err
	}
	var envios []envioDejado // se leen todos antes de dejar ninguno
	for _, a := range p.args[2:] {
		if a == "-" {
			return uso("Pasa la ruta de cada archivo: su nombre es el que se deja.")
		}
		texto, err := p.leerArchivo(a, maxDejado)
		if err != nil {
			return err
		}
		envios = append(envios, envioDejado{filepath.Base(a), base64.StdEncoding.EncodeToString([]byte(texto))})
	}
	var todo struct {
		Files  []archivoDejado `json:"files"`
		Public bool            `json:"public"`
		Note   string          `json:"note"`
	}
	for _, e := range envios {
		x, err := p.dejarUno(ruta, e)
		if err != nil {
			return err
		}
		todo.Files, todo.Public, todo.Note = append(todo.Files, x.File), x.Public, x.Note
	}
	p.diSinJSON("%s", linea(todo.Note))
	return p.soltarJSON(todo)
}

func (p *peticion) pedidoDejado() error {
	ruta, err := p.dejadosRuta()
	if err != nil {
		return err
	}
	return leer(p, ruta, nil, func(x struct {
		Files []archivoDejado `json:"files"`
	}) {
		for _, f := range x.Files {
			p.diDejado(f)
		}
		if len(x.Files) == 0 {
			p.di("No hay nada dejado en este pedido.")
		}
	})
}

func (p *peticion) pedidoLeer() error {
	q := url.Values{}
	if v, ok := p.valores["rev"]; ok {
		n, err := numero(v, "--rev")
		if err != nil {
			return err
		}
		q.Set("rev", strconv.FormatUint(n, 10))
	}
	ruta, err := p.dejadoRuta()
	if err != nil {
		return err
	}
	datos, err := p.api(http.MethodGet, ruta, q, nil)
	if err != nil {
		return err
	}
	type contenido struct {
		archivoDejado
		Text   string `json:"text"`
		Base64 string `json:"content_base64"`
	}
	var f contenido
	if json.Unmarshal(datos, &f) != nil {
		return fallo(salidaServidor, "El servidor contestó algo que no se entiende.")
	}
	if destino, ok := p.valores["o"]; ok {
		crudo := []byte(f.Text)
		if f.Base64 != "" {
			if crudo, err = base64.StdEncoding.DecodeString(f.Base64); err != nil {
				return fallo(salidaServidor, "El servidor contestó algo que no se entiende.")
			}
		}
		return p.guardarDejado(destino, crudo)
	}
	return pintarRespuesta(p, datos, func(f contenido) {
		p.diDejado(f.archivoDejado)
		if f.Base64 != "" {
			p.di("No es texto: guárdalo con -o <archivo>.")
			return
		}
		p.cuerpo(f.Text)
	})
}

// guardarDejado escribe los bytes en un archivo nuevo. No pisa nada.
func (p *peticion) guardarDejado(destino string, datos []byte) error {
	mal := fallo(salidaOtro, "No se guardó en "+linea(destino)+": ya existe o no se puede escribir ahí.")
	f, err := os.OpenFile(destino, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return mal
	}
	_, err = f.Write(datos)
	if cerrar := f.Close(); err == nil {
		err = cerrar
	}
	if err != nil {
		_ = os.Remove(destino) // lo creó esta orden: a medias estorbaría al repetirla
		return mal
	}
	p.diSinJSON("Guardado en %s.", linea(destino))
	return p.soltarJSON(archivoGuardado{Path: destino})
}

func (p *peticion) pedidoQuitar() error {
	ruta, err := p.dejadoRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, ruta, nil, nil, func(struct{}) { p.di("Quitado.") })
}
