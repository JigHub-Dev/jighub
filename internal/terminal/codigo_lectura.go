package terminal

// Lo que hace cómodo leer código desde un programa: tramos («ruta:12-30»), varios archivos en una llamada, el JSON recortado a
// lo que se pidió y errores que dicen con qué orden seguir.

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"jighub/internal/terminalid"
)

// maxArchivosPorLlamada es lo que «archivo ver» lee de una vez; cada uno es una petición.
const maxArchivosPorLlamada = 20

// leerRecortado es leer, pero antes pasa la respuesta por `recorta`: así --json enseña lo mismo que el texto (un tramo, un tope).
func leerRecortado[T any](p *peticion, ruta string, q url.Values, recorta func(map[string]any) error, pintar func(T)) error {
	datos, err := p.api(http.MethodGet, ruta, q, nil)
	if err != nil {
		return err
	}
	if recorta != nil {
		if datos, err = recortaJSON(datos, recorta); err != nil {
			return err
		}
	}
	return pintarRespuesta(p, datos, pintar)
}

func recortaJSON(datos []byte, recorta func(map[string]any) error) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(datos))
	dec.UseNumber() // un @N o un tamaño no pasan por coma flotante
	var v map[string]any
	if dec.Decode(&v) != nil {
		return nil, fallo(salidaServidor, "El servidor contestó algo que no se entiende.")
	}
	if err := recorta(v); err != nil {
		return nil, err
	}
	return json.Marshal(v)
}

// entero es un número de una respuesta leída con UseNumber; 0 si no lo es.
func entero(v any) int {
	n, _ := v.(json.Number)
	i, _ := strconv.Atoi(n.String())
	return i
}

// yaDiceAdonde es si el «no está» del servidor ya cuenta que la ruta se movió o se quitó: su mensaje trae el paso siguiente.
func yaDiceAdonde(respuesta []byte) bool {
	var r struct {
		Error struct {
			Details struct {
				MovedTo   string `json:"moved_to"`
				RemovedIn uint64 `json:"removed_in"`
			} `json:"details"`
		} `json:"error"`
	}
	return json.Unmarshal(respuesta, &r) == nil && (r.Error.Details.MovedTo != "" || r.Error.Details.RemovedIn != 0)
}

// conPista añade a un «no existe» con qué orden seguir.
func conPista(err error, pista string) error {
	var f *falla
	if !errors.As(err, &f) || f.salida != salidaNoExiste || yaDiceAdonde(f.json) {
		return err
	}
	con := *f
	con.msg += "\n" + pista
	return &con
}

// pistaRuta es la pista de las órdenes que leen una ruta del proyecto.
func (p *peticion) pistaRuta(proyecto, ruta string) string {
	nombre := ruta[strings.LastIndex(ruta, "/")+1:]
	return p.tr("Busca la ruta: ") + terminalid.Nombre + " buscar-archivos " + linea(proyecto) + " " + linea(nombre) +
		p.tr("  (una carpeta: ") + terminalid.Nombre + " archivos " + linea(proyecto) + p.tr(" --ruta CARPETA; lo borrado: ") + terminalid.Nombre + " borrados " + linea(proyecto) + ")"
}

var reTramoEnRuta = regexp.MustCompile(`^(.+):([0-9]+(?:-[0-9]+)?)$`)

// tramoAparte parte un último argumento «ruta:12-30» en la ruta y el tramo.
func tramoAparte(args []string) []string {
	if n := len(args); n > 0 {
		if m := reTramoEnRuta.FindStringSubmatch(args[n-1]); m != nil {
			return append(args[:n-1:n-1], m[1], m[2])
		}
	}
	return args
}

// tramoDeLaRuta deja que «ruta:12-30», en el segundo argumento, haga de --lineas.
func (p *peticion) tramoDeLaRuta() {
	if m := reTramoEnRuta.FindStringSubmatch(p.args[1]); m != nil && p.valores["lineas"] == "" {
		p.args[1], p.valores["lineas"] = m[1], m[2]
	}
}

// archivoPedido es uno de los archivos de «archivo ver»; desde 0 es entero.
type archivoPedido struct {
	ruta         string
	desde, hasta int
}

// pedidoDe lee «ruta», «ruta:12» o «ruta:12-30».
func pedidoDe(arg string) (archivoPedido, error) {
	m := reTramoEnRuta.FindStringSubmatch(arg)
	if m == nil {
		return archivoPedido{ruta: arg}, nil
	}
	desde, hasta, err := tramoLineas(m[2])
	if err != nil {
		return archivoPedido{}, uso("El tramo de «" + linea(arg) + "» es una línea o de menor a mayor, como ruta:12 o ruta:12-30.")
	}
	return archivoPedido{ruta: m[1], desde: desde, hasta: hasta}, nil
}

// lineasDe parte un texto en líneas sin contar el salto final.
func lineasDe(texto string) []string {
	if texto == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(texto, "\n"), "\n")
}

// tramoDe deja de `todas` las líneas pedidas; hasta es la última que de verdad hay.
func tramoDe(todas []string, desde, hasta int) (tramo []string, ultima int) {
	if desde == 0 {
		return todas, len(todas)
	}
	ultima = min(hasta, len(todas))
	return todas[desde-1 : ultima], ultima
}

// numeradas pone delante de cada línea su número.
func numeradas(lineas []string, desde int) []string {
	out := make([]string, len(lineas))
	for i, l := range lineas {
		out[i] = strconv.Itoa(desde+i) + "\t" + l
	}
	return out
}
