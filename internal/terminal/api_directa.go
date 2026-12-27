package terminal

// `api`: lo que no tiene orden, como `gh api`. Solo contra el servidor de la sesión y dentro de /api/v1; imprime el JSON de la
// respuesta, sin cabeceras ni el token. Los archivos locales se leen como en `escribir`: sin seguir enlaces.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Topes de --paginar: páginas de partida y como mucho, lo que se espera ante un 429 y cuántos seguidos se aguantan.
const (
	paginasAPI    = 100
	paginasAPIMax = 1000
	esperaAPIMax  = 120 * time.Second
	reintentosAPI = 5
	// maxClaveIdempotencia es lo que admite la API.
	maxClaveIdempotencia = 200
)

// bytesAPIMax es cuánto junta --paginar antes de parar (variable para las pruebas).
var bytesAPIMax = 32 << 20

func ordenesAPI() []orden {
	return []orden{{ruta: "api", args: "<ruta>", opts: "[--metodo GET|POST|PUT|PATCH|DELETE] [--datos JSON | --datos-de ARCHIVO] [--paginar [--max-paginas N]] [--clave-idempotencia X] [--ver-etag] [--si-etag ETAG]", n: 1,
		valores: []string{"metodo", "datos", "datos-de", "max-paginas", "clave-idempotencia", "si-etag"}, marcas: []string{"paginar", "ver-etag"}, hacer: (*peticion).apiDirecta,
		ayuda: "Lo que no tiene orden: llama a una ruta de la API (dentro de /api/v1, como /projects/org/proyecto/issues, con su consulta) en el\nservidor en el que entraste, e imprime el JSON. Sin --metodo, GET. --datos es el cuerpo en JSON; --datos-de lo lee de un archivo (no de un\nenlace simbólico) o, con «-», de la entrada. Las rutas salen en /openapi.json.\n--paginar (solo GET) sigue next_cursor y saca un solo JSON con todos los elementos de «data»; para en --max-paginas (100; hasta 1000) o en\n32 MiB y dice por la salida de errores desde qué cursor seguir. Ante un 429 espera lo que pide el servidor y sigue. Con ?limit=100 pide menos\nveces. --clave-idempotencia (solo POST): repetir con la misma clave y el mismo cuerpo no duplica (10 minutos).\nUn GET, y los POST que crean algo (issues, comentarios, propuestas...), se repiten solos ante un corte de red o un 429/503 de 30 s como\nmucho; las demás escrituras, nunca.\nPara no pisar el cambio de otro: lee con --ver-etag (lo escribe en la salida de errores) y cambia con --si-etag; si ya no es ese,\nno se escribe nada."}}
}

var metodosAPI = []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete}

// rutaDeAPI comprueba lo escrito y lo deja como ruta y consulta bajo /api/v1. Los puntos y barras escapados cuentan como los
// de verdad.
func rutaDeAPI(dicho string) (string, url.Values, error) {
	mala := uso("La ruta va dentro de /api/v1 del servidor en el que entraste, como /projects/organización/proyecto/issues: empieza por «/», sin dirección completa y sin «//», «..» ni «#».")
	if strings.ContainsFunc(dicho, func(r rune) bool { return r < 0x20 || r == 0x7f }) || strings.Contains(dicho, "#") {
		return "", nil, mala
	}
	ruta, consulta, _ := strings.Cut(dicho, "?")
	if !strings.HasPrefix(ruta, "/") || strings.Contains(ruta, "//") {
		return "", nil, mala
	}
	llana, err := url.PathUnescape(ruta)
	if err != nil || strings.Contains(llana, `\`) {
		return "", nil, mala
	}
	for _, parte := range strings.Split(llana, "/") {
		if parte == "." || parte == ".." {
			return "", nil, mala
		}
	}
	// Escribir el prefijo vale igual.
	if resto, con := strings.CutPrefix(ruta, "/api/v1"); con && (resto == "" || strings.HasPrefix(resto, "/")) {
		ruta = resto
	}
	q, err := url.ParseQuery(consulta)
	if ruta == "" || err != nil {
		return "", nil, mala
	}
	return "/api/v1" + ruta, q, nil
}

// datosDeAPI es el cuerpo que dicen --datos o --datos-de; nil si ninguno.
func (p *peticion) datosDeAPI() ([]byte, error) {
	texto, directo := p.valores["datos"]
	origen, de := p.valores["datos-de"]
	var datos []byte
	switch {
	case directo && de:
		return nil, uso("Usa --datos o --datos-de, no los dos.")
	case directo:
		datos = []byte(texto)
	case de && origen == "-":
		leido, err := p.leerArchivo(origen, maxParche)
		if err != nil {
			return nil, err
		}
		datos = []byte(leido)
	case de:
		leido, _, err := leerParaSubir(origen, maxParche)
		if err != nil {
			return nil, err
		}
		datos = leido
	default:
		return nil, nil
	}
	if !json.Valid(datos) {
		return nil, uso("El cuerpo tiene que ser JSON.")
	}
	return datos, nil
}

func (p *peticion) apiDirecta() error {
	ruta, q, err := rutaDeAPI(p.args[0])
	if err != nil {
		return err
	}
	metodo := http.MethodGet
	if m, dicho := p.valores["metodo"]; dicho {
		metodo = strings.ToUpper(m)
	}
	if !slices.Contains(metodosAPI, metodo) {
		return uso("--metodo es GET, POST, PUT, PATCH o DELETE.")
	}
	datos, err := p.datosDeAPI()
	if err != nil {
		return err
	}
	if datos != nil && metodo == http.MethodGet {
		return uso("Con datos di --metodo (POST, PUT, PATCH o DELETE): una lectura no lleva cuerpo.")
	}
	paginar := p.marcas["paginar"]
	if paginar && metodo != http.MethodGet {
		return uso("--paginar solo vale para leer (GET).")
	}
	tope := paginasAPI
	if n, dicho := p.valores["max-paginas"]; dicho {
		if !paginar {
			return uso("--max-paginas va con --paginar.")
		}
		tope, err = strconv.Atoi(n)
		if err != nil || tope < 1 || tope > paginasAPIMax {
			return uso("--max-paginas es un número de 1 a 1000.")
		}
	}
	clave, conClave := p.valores["clave-idempotencia"]
	if conClave {
		if metodo != http.MethodPost {
			return uso("--clave-idempotencia solo vale con --metodo POST.")
		}
		if clave == "" || len(clave) > maxClaveIdempotencia || strings.ContainsFunc(clave, func(r rune) bool { return r <= 0x20 || r >= 0x7f }) {
			return uso("--clave-idempotencia: de 1 a 200 letras, números o signos, sin espacios ni acentos.")
		}
	}
	etag, siEtag := p.valores["si-etag"]
	if siEtag && (metodo == http.MethodGet || metodo == http.MethodPost || etag == "" || strings.ContainsFunc(etag, func(r rune) bool { return r <= 0x20 || r >= 0x7f })) {
		return uso("--si-etag va con --metodo PUT, PATCH o DELETE y el ETag que dio --ver-etag.")
	}
	if p.marcas["ver-etag"] && (metodo != http.MethodGet || paginar) {
		return uso("--ver-etag va con una lectura (GET) sin --paginar.")
	}
	s, err := p.sesionVigente("")
	if err != nil {
		return err
	}
	for _, secreto := range []string{s.Token, s.Refresco} {
		if len(secreto) >= 8 && (strings.Contains(p.args[0], secreto) || strings.Contains(clave, secreto) || bytes.Contains(datos, []byte(secreto))) {
			return uso("Lo que ibas a enviar lleva el token de tu sesión: no se envía.")
		}
	}
	if paginar {
		return p.paginarAPI(ruta, q, tope)
	}
	cab := map[string]string{}
	if datos != nil {
		cab["Content-Type"] = "application/json"
	}
	if conClave {
		cab["Idempotency-Key"] = clave
	}
	if siEtag {
		cab["If-Match"] = etag
	}
	r, err := p.enviarEntero(metodo, ruta, q, datos, cab)
	if err != nil {
		var f *falla
		// Sin estado no hubo respuesta: con la clave se puede repetir.
		if conClave && errors.As(err, &f) && f.estado == 0 && f.salida == salidaServidor {
			return fallo(f.salida, f.msg+"\nCon la misma --clave-idempotencia y los mismos datos, repetir no duplica (10 minutos).")
		}
		return err
	}
	if r.cab.Get("Idempotency-Replayed") == "true" {
		fmt.Fprintln(p.err, p.tr("Respuesta repetida: ese envío ya se había hecho con esa clave y no se hizo otra vez."))
	}
	if p.marcas["ver-etag"] {
		fmt.Fprintln(p.err, "ETag: "+linea(r.cab.Get("Etag")))
	}
	res := r.datos
	if len(bytes.TrimSpace(res)) == 0 {
		res = []byte(`{"ok":true}`)
	}
	return p.escribeAPI(res)
}

// escribeAPI imprime la respuesta de `api`.
func (p *peticion) escribeAPI(res []byte) error {
	if !json.Valid(res) {
		return fallo(salidaOtro, "La petición salió bien, pero la respuesta no es JSON: esa ruta baja un archivo o un texto. Usa su orden o la web.")
	}
	if err := escribeJSON(p.e.Salida, p.ocultos, res); err != nil {
		return fallo(salidaServidor, err.Error())
	}
	return nil
}

// paginarAPI sigue next_cursor de una lista {data, next_cursor} y la escribe junta: los demás campos son los de la primera página
// y next_cursor queda en null si se llegó al final. Para cuando no hay más, cuando el cursor no avanza (una lista de eventos al día) o
// en un tope; una página vacía con cursor no es el final.
func (p *peticion) paginarAPI(ruta string, q url.Values, tope int) error {
	var junto map[string]json.RawMessage
	elementos := []json.RawMessage{}
	cursor := q.Get("cursor")
	paginas, leido, seguidos := 0, 0, 0
	corte := ""
	var causa error
	p.ctx = sinEsperar429(p.ctx) // el 429 lo espera este bucle, con su propio tope
	for {
		res, err := p.enviar(http.MethodGet, ruta, q, nil, nil)
		if err != nil {
			var f *falla
			if errors.As(err, &f) && f.estado == http.StatusTooManyRequests && seguidos < reintentosAPI {
				espera := time.Duration(f.espera) * time.Second
				if espera <= 0 {
					espera = 5 * time.Second
				}
				if espera <= esperaAPIMax {
					seguidos++
					fmt.Fprintf(p.err, p.tr("El servidor pide ir más despacio: se sigue en %d s.\n"), int(espera/time.Second))
					if err := p.e.Dormir(p.ctx, espera); err != nil {
						return err
					}
					continue
				}
			}
			if junto == nil {
				return err
			}
			corte, causa = p.tr("falló una página"), err
			break
		}
		seguidos = 0
		var pagina map[string]json.RawMessage
		var datos []json.RawMessage
		var siguiente string
		lista := json.Unmarshal(res, &pagina) == nil && json.Unmarshal(pagina["data"], &datos) == nil && datos != nil
		_ = json.Unmarshal(pagina["next_cursor"], &siguiente) // null o sin él: no hay más
		if !lista {
			if junto != nil {
				corte, causa = "una página no era una lista", fallo(salidaServidor, "El servidor contestó algo que no se entiende.")
				break
			}
			if siguiente != "" {
				fmt.Fprintf(p.err, p.tr("Esta respuesta no es una lista {data, next_cursor}: solo va la primera página. Sigue con ?cursor=%s\n"), linea(siguiente))
			}
			return p.escribeAPI(res)
		}
		if junto == nil {
			junto = pagina
		}
		if raw, hay := pagina["next_cursor"]; hay {
			junto["next_cursor"] = raw
		} else {
			delete(junto, "next_cursor")
		}
		elementos = append(elementos, datos...)
		paginas++
		leido += len(res)
		if siguiente == "" || siguiente == cursor {
			break
		}
		cursor = siguiente
		q.Set("cursor", cursor)
		if paginas >= tope {
			corte = fmt.Sprintf(p.tr("tope de %d páginas (--max-paginas)"), tope)
			break
		}
		if leido >= bytesAPIMax {
			corte = fmt.Sprintf(p.tr("tope de %d MiB"), bytesAPIMax>>20)
			break
		}
	}
	todo, err := json.Marshal(elementos)
	if err != nil {
		return err
	}
	junto["data"] = todo
	res, err := json.Marshal(junto)
	if err != nil {
		return err
	}
	if err := p.escribeAPI(res); err != nil {
		return err
	}
	if corte != "" {
		fmt.Fprintf(p.err, p.tr("Cortado (%s): van %d elementos de %d páginas. Para seguir, la misma orden con cursor=%s en la consulta.\n"), corte, len(elementos), paginas, linea(cursor))
	}
	return causa
}
