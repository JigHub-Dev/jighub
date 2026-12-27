package terminal

// Resultados de pruebas en XML JUnit (internal/testresults): enviarlos sobre un @N o una versión de propuesta, verlos, y las
// inestables y más lentas. Nombres, mensajes y salidas los escribió quien envió el informe: salen por linea() y bloque().

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func ordenesResultadosPruebas() []orden {
	return []orden{
		{ruta: "analisis junit", args: "<org/proyecto> <@N|propuesta:N@V> <archivo>", opts: "[--categoria C] [--quitar-prefijo P]", n: 3, valores: []string{"categoria", "quitar-prefijo"}, hacer: (*peticion).pruebasEnviar,
			ayuda: "Envía los resultados de las pruebas en XML JUnit del cambio @N, o de la versión V de la propuesta N con propuesta:N@V («-» los\nlee de la entrada). Cada envío se conserva: usa --categoria para separar plataformas; las partes de una batería pueden ir sueltas. Pide project.checks.\nEjemplo: jh analisis junit acme/api @120 report.xml --categoria linux"},
		{ruta: "analisis pruebas", args: "<org/proyecto> <@N|propuesta:N[@V]>", opts: "[--todas] " + optPagina, n: 2, valores: paginadas, marcas: []string{"todas"}, hacer: (*peticion).pruebasVer,
			ayuda: "Cómo salieron las pruebas de un cambio o de una propuesta: cuántas pasan y las que fallan, primero, con su mensaje, su sitio y su salida\n(recortada a 40 líneas; está entera con --json). Con --todas, también las que pasaron y las saltadas. Pide poder entrar cambios.\nEjemplo: jh analisis pruebas acme/api @120"},
		{ruta: "analisis inestables", args: "<org/proyecto>", n: 1, hacer: (*peticion).pruebasInestables,
			ayuda: "Las pruebas que pasaron y fallaron sobre el mismo @N o la misma versión, entre los resultados enviados. Pide poder entrar cambios."},
		{ruta: "analisis lentas", args: "<org/proyecto>", n: 1, hacer: (*peticion).pruebasLentas,
			ayuda: "Las pruebas que más tardan en el último @N con resultados. Pide poder entrar cambios."},
	}
}

type envioPruebas struct {
	URL      string `json:"url"`
	Category string `json:"category"`
	Tests    int    `json:"tests"`
	Failed   int    `json:"failed"`
	Skipped  int    `json:"skipped"`
	Omitted  int    `json:"omitted"`
}

type resultadoPrueba struct {
	Category   string `json:"category"`
	Suite      string `json:"suite"`
	Class      string `json:"class"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	DurationMs int64  `json:"duration_ms"`
	Path       string `json:"path"`
	Line       int    `json:"line"`
	Message    string `json:"message"`
	Detail     string `json:"detail"`
}

// nombre es cómo se nombra una prueba en una línea.
func nombrePrueba(suite, class, name string) string {
	if class == "" {
		class = suite
	}
	if class == "" {
		return linea(name)
	}
	return linea(class) + " › " + linea(name)
}

var estadosPrueba = map[string]string{"failed": "FALLA", "error": "ERROR", "flaky": "inestable", "skipped": "saltada", "passed": "pasa"}

func duracionMs(ms int64) string {
	return (time.Duration(ms) * time.Millisecond).String()
}

func (p *peticion) pruebaLinea(x resultadoPrueba) {
	donde := linea(x.Path)
	if donde != "" && x.Line > 0 {
		donde += ":" + strconv.Itoa(x.Line)
	}
	p.di("%s", partes(p.tr(estadosPrueba[x.Status]), linea(x.Category), nombrePrueba(x.Suite, x.Class, x.Name), donde, duracionMs(x.DurationMs)))
	if x.Message != "" {
		p.di("  %s", linea(x.Message))
	}
	p.salidaPrueba(x.Detail)
}

// lineasSalida es cuánto se enseña de la salida de una prueba: el principio y el final, donde suele estar el error.
const lineasSalida = 40

func (p *peticion) salidaPrueba(s string) {
	l := strings.Split(strings.TrimRight(strings.ReplaceAll(s, "\r\n", "\n"), "\n"), "\n")
	sobran := len(l) - lineasSalida
	if sobran <= 0 {
		p.cuerpo(s)
		return
	}
	p.cuerpo(strings.Join(l[:lineasSalida/2], "\n"))
	p.di("  … %d líneas sin enseñar; está entera con --json", sobran)
	p.cuerpo(strings.Join(l[len(l)-lineasSalida/2:], "\n"))
}

func (p *peticion) pruebasEnviar() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{}
	destino, _, err := p.destinoInforme(1, q)
	if err != nil {
		return err
	}
	if v := p.valores["categoria"]; v != "" {
		q.Set("category", v)
	}
	if v := p.valores["quitar-prefijo"]; v != "" {
		q.Set("strip_prefix", v)
	}
	cuerpo, err := p.informeDe(p.args[2])
	if err != nil {
		return err
	}
	datos, err := p.enviar(http.MethodPost, base+destino+"/analysis/junit", q, cuerpo, map[string]string{
		"Content-Type": "application/xml", "Content-Encoding": "gzip",
		"Expect": "100-continue",
	})
	if err != nil {
		return err
	}
	return pintarRespuesta(p, datos, func(x envioPruebas) {
		fuera := ""
		if x.Omitted > 0 {
			fuera = strconv.Itoa(x.Omitted) + p.tr(" sin guardar por el tope")
		}
		p.di("%s", partes(linea(x.Category), strconv.Itoa(x.Tests)+" pruebas", strconv.Itoa(x.Failed)+" fallan",
			strconv.Itoa(x.Skipped)+" saltadas", fuera))
		if x.URL != "" {
			p.di("  %s", linea(x.URL))
		}
	})
}

func (p *peticion) pruebasVer() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	var destino string
	if resto, propuesta := strings.CutPrefix(p.args[1], "propuesta:"); propuesta {
		num, version, conVersion := strings.Cut(resto, "@")
		n, err := numero(strings.TrimPrefix(num, "#"), "El número de la propuesta")
		if err != nil {
			return err
		}
		if conVersion {
			v, err := numero(version, "La versión")
			if err != nil {
				return err
			}
			q.Set("version", n10(v))
		}
		destino = "/proposals/" + n10(n)
	} else {
		tx, err := p.cambioArg(1)
		if err != nil {
			return err
		}
		destino = "/changes/" + tx
	}
	if p.marcas["todas"] {
		q.Set("all", "true")
	}
	return leer(p, base+destino+"/tests", q, func(x struct {
		Tests      int               `json:"tests"`
		Passed     int               `json:"passed"`
		Failed     int               `json:"failed"`
		Flaky      int               `json:"flaky"`
		Skipped    int               `json:"skipped"`
		DurationMs int64             `json:"duration_ms"`
		Data       []resultadoPrueba `json:"data"`
		NextCursor string            `json:"next_cursor"`
	}) {
		if x.Tests == 0 {
			p.di("No hay resultados de pruebas.")
			return
		}
		p.di("%d pruebas: %d pasan, %d fallan, %d inestables, %d saltadas (%s)", x.Tests, x.Passed, x.Failed, x.Flaky, x.Skipped, duracionMs(x.DurationMs))
		for _, t := range x.Data {
			p.pruebaLinea(t)
		}
		if x.NextCursor != "" {
			p.di("Hay más: --cursor %s", linea(x.NextCursor))
		}
	})
}

func (p *peticion) pruebasInestables() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return leer(p, base+"/tests/flaky", url.Values{}, func(x struct {
		Data []struct {
			Category string `json:"category"`
			Suite    string `json:"suite"`
			Class    string `json:"class"`
			Name     string `json:"name"`
			Path     string `json:"path"`
			Contents int    `json:"contents"`
			LastTx   uint64 `json:"last_tx"`
		} `json:"data"`
	}) {
		if len(x.Data) == 0 {
			p.di("Ninguna prueba ha pasado y fallado sobre el mismo contenido.")
		}
		for _, t := range x.Data {
			ultimo := ""
			if t.LastTx > 0 {
				ultimo = p.tr("la última, en @") + n10(t.LastTx)
			}
			p.di("%s", partes(linea(t.Category), nombrePrueba(t.Suite, t.Class, t.Name), linea(t.Path), "veces: "+strconv.Itoa(t.Contents), ultimo))
		}
	})
}

func (p *peticion) pruebasLentas() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	return leer(p, base+"/tests/slow", url.Values{}, func(x struct {
		Tx   uint64            `json:"tx"`
		Data []resultadoPrueba `json:"data"`
	}) {
		if len(x.Data) == 0 {
			p.di("No hay resultados de pruebas de ningún @N.")
			return
		}
		p.di("Del @%s:", n10(x.Tx))
		for _, t := range x.Data {
			p.di("%s", partes(duracionMs(t.DurationMs), linea(t.Category), nombrePrueba(t.Suite, t.Class, t.Name), linea(t.Path)))
		}
	})
}
