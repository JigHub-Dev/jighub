package terminal

// Resultados de análisis (docs/diseno/RESULTADOS-DE-ANALISIS.md): enviar informes SARIF y de cobertura de un @N, verlos y
// descartar con motivo. Todo lo que trae un informe lo escribió quien lo envió: sale por linea().

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Los del servidor (internal/analysis: MaxRaw y MaxBody): se comprueban antes de mandar nada.
const (
	maxInforme      = 32 << 20
	maxInformeViaja = 16 << 20
)

type informe struct {
	ID       string `json:"id"`
	Tx       uint64 `json:"tx"`
	Kind     string `json:"kind"`
	Tool     string `json:"tool"`
	Category string `json:"category"`
	Current  bool   `json:"current"`
	Results  int    `json:"results"`
	Omitted  int    `json:"omitted"`
	Unplaced int    `json:"unplaced"`
	// Solo llega al enviar cobertura XML o JaCoCo.
	UnplacedFiles []string `json:"unplaced_files"`
	LinesTotal    int64    `json:"lines_total"`
	LinesCovered  int64    `json:"lines_covered"`
}

type hallazgo struct {
	ID        string `json:"id"`
	State     string `json:"state"`
	Tx        uint64 `json:"tx"`
	Tool      string `json:"tool"`
	RuleID    string `json:"rule_id"`
	Level     string `json:"level"`
	Severity  string `json:"severity"`
	Path      string `json:"path"`
	Line      int    `json:"line"`
	Message   string `json:"message"`
	Dismissed *struct {
		By     string `json:"by"`
		Reason string `json:"reason"`
	} `json:"dismissed"`
}

type cubierto struct {
	Tx           uint64     `json:"tx"`
	Format       string     `json:"format"`
	Category     string     `json:"category"`
	Path         string     `json:"path"`
	LinesTotal   int        `json:"lines_total"`
	LinesCovered int        `json:"lines_covered"`
	Uncovered    [][2]int32 `json:"uncovered"`
}

func porciento(cubiertas, total int64) string {
	if total <= 0 {
		return "sin líneas"
	}
	// Hacia abajo: un 99,96 % no es todo.
	d := cubiertas * 1000 / total
	return strconv.FormatInt(d/10, 10) + "." + strconv.FormatInt(d%10, 10) + " % (" + strconv.FormatInt(cubiertas, 10) + " de " + strconv.FormatInt(total, 10) + " líneas)"
}

func (p *peticion) informeLinea(x informe) {
	vigente := ""
	if x.Current {
		vigente = "vigente"
	}
	cuanto := strconv.Itoa(x.Results) + " resultados"
	if x.Kind == "coverage" {
		cuanto = porciento(x.LinesCovered, x.LinesTotal) + " en " + strconv.Itoa(x.Results) + " archivos"
	}
	fuera := ""
	if x.Omitted > 0 {
		fuera = strconv.Itoa(x.Omitted) + " fuera"
	}
	if x.Unplaced > 0 {
		fuera = partes(fuera, strconv.Itoa(x.Unplaced)+" sin ruta del proyecto")
	}
	p.di("%s", partes(linea(x.ID), "@"+n10(x.Tx), linea(x.Kind), linea(x.Tool), linea(x.Category), cuanto, fuera, vigente))
	if len(x.UnplacedFiles) == 0 {
		return
	}
	p.di("  Sin un archivo de @%s que case (revisa --quitar-prefijo y --carpeta-fuentes):", n10(x.Tx))
	for _, f := range x.UnplacedFiles {
		p.di("    %s", linea(f))
	}
	if n := x.Unplaced - len(x.UnplacedFiles); n > 0 {
		p.di("    y %d más", n)
	}
}

// ---- enviar ----

// informeDe lee el archivo que se va a enviar («-» es la entrada estándar) y lo comprime.
func (p *peticion) informeDe(ruta string) ([]byte, error) {
	var datos []byte
	if ruta == "-" {
		if p.e.EntradaEsTerminal {
			return nil, uso("«-» lee de una tubería: pasa el informe con < o |.")
		}
		var err error
		if datos, err = io.ReadAll(io.LimitReader(p.e.Entrada, maxInforme+1)); err != nil {
			return nil, fallo(salidaOtro, "No se pudo leer lo que pasaste.")
		}
		if len(datos) > maxInforme {
			return nil, uso("El informe pasa de 32 MiB: repártelo por categorías.")
		}
	} else {
		var err error
		if datos, _, err = leerParaSubir(ruta, maxInforme); err != nil {
			return nil, err
		}
	}
	if len(datos) == 0 {
		return nil, uso("El informe está vacío.")
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(datos); err != nil {
		return nil, fallo(salidaOtro, "No se pudo comprimir el informe.")
	}
	if err := zw.Close(); err != nil {
		return nil, fallo(salidaOtro, "No se pudo comprimir el informe.")
	}
	if buf.Len() > maxInformeViaja {
		return nil, uso("El informe comprimido pasa de 16 MiB: repártelo por categorías.")
	}
	return buf.Bytes(), nil
}

// enviarInforme manda el informe de `analisis sarif` o `analisis cobertura` a su ruta.
func enviarInforme[T any](p *peticion, cual, tipo string, q url.Values, pintar func(T)) error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	tx, err := p.cambioArg(1)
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
	datos, err := p.enviar(http.MethodPost, base+"/changes/"+tx+"/analysis/"+cual, q, cuerpo, map[string]string{
		"Content-Type": tipo, "Content-Encoding": "gzip",
		"Expect": "100-continue", // lo que se va a rechazar se sabe antes de mandar el informe
	})
	if err != nil {
		return err
	}
	return pintarRespuesta(p, datos, pintar)
}

func (p *peticion) analisisSarif() error {
	return enviarInforme(p, "sarif", "application/sarif+json", url.Values{}, func(x struct {
		Reports []informe `json:"reports"`
	}) {
		for _, r := range x.Reports {
			p.informeLinea(r)
		}
	})
}

func (p *peticion) analisisCobertura() error {
	formato := p.valores["formato"]
	if formato == "" {
		return uso("Falta --formato (go, lcov, cobertura o jacoco).")
	}
	q := url.Values{"format": {formato}}
	if v := p.valores["carpeta-fuentes"]; v != "" {
		q.Set("source_root", v)
	}
	// Qué formatos hay y qué valores admiten lo decide el servidor.
	return enviarInforme(p, "coverage", "text/plain; charset=utf-8", q, p.informeLinea)
}

// ---- ver ----

// analisisConsulta es la ruta del análisis del proyecto y la consulta con la página, --cambio y las opciones que se copian.
func (p *peticion) analisisConsulta(copiar map[string]string) (string, url.Values, error) {
	base, err := p.proyecto(0)
	if err != nil {
		return "", nil, err
	}
	q, err := p.pagina()
	if err != nil {
		return "", nil, err
	}
	if v, ok := p.valores["cambio"]; ok {
		n, err := numero(strings.TrimPrefix(v, "@"), "--cambio")
		if err != nil {
			return "", nil, err
		}
		q.Set("tx", strconv.FormatUint(n, 10))
	}
	for opcion, nombre := range copiar {
		if v := p.valores[opcion]; v != "" {
			q.Set(nombre, v)
		}
	}
	return base + "/analysis", q, nil
}

func (p *peticion) analisisInformes() error {
	ruta, q, err := p.analisisConsulta(nil)
	if err != nil {
		return err
	}
	return lista(p, ruta+"/reports", q, "No hay informes.", p.informeLinea)
}

func (p *peticion) analisisResultados() error {
	ruta, q, err := p.analisisConsulta(map[string]string{"estado": "state", "nivel": "level", "gravedad": "severity", "ruta": "path", "herramienta": "tool"})
	if err != nil {
		return err
	}
	if p.marcas["seguridad"] {
		q.Set("security", "true")
	}
	return lista(p, ruta+"/findings", q, "No hay resultados que cumplan eso.", func(x hallazgo) {
		donde := linea(x.Path)
		if donde != "" && x.Line > 0 {
			donde += ":" + strconv.Itoa(x.Line)
		}
		p.di("%s", partes(linea(x.ID), linea(x.Level), linea(x.Severity), donde, linea(x.Tool+" "+x.RuleID), "@"+n10(x.Tx), linea(x.Message)))
		if d := x.Dismissed; d != nil {
			p.di("  Descartado %s: %s", arroba(d.By), linea(d.Reason))
		}
	})
}

func (p *peticion) analisisCubierto() error {
	ruta, q, err := p.analisisConsulta(map[string]string{"ruta": "path", "herramienta": "tool"})
	if err != nil {
		return err
	}
	return lista(p, ruta+"/coverage", q, "No hay cobertura de eso.", func(x cubierto) {
		p.di("%s", partes(linea(x.Path), porciento(int64(x.LinesCovered), int64(x.LinesTotal)), "@"+n10(x.Tx), linea(x.Format), linea(x.Category)))
		if len(x.Uncovered) == 0 {
			return
		}
		var tramos []string
		for _, t := range x.Uncovered {
			s := strconv.Itoa(int(t[0]))
			if t[1] != t[0] {
				s += "-" + strconv.Itoa(int(t[1]))
			}
			tramos = append(tramos, s)
		}
		p.di("  Sin cubrir: %s", strings.Join(tramos, ", "))
	})
}

// ---- descartar ----

func (p *peticion) hallazgoRuta() (string, string, error) {
	base, err := p.proyecto(0)
	if err != nil {
		return "", "", err
	}
	id, err := p.idArg(1)
	return base + "/analysis/findings/" + id, id, err
}

func (p *peticion) analisisDescartar() error {
	ruta, id, err := p.hallazgoRuta()
	if err != nil {
		return err
	}
	motivo := p.valores["motivo"]
	if strings.TrimSpace(motivo) == "" {
		return uso("Falta --motivo: por qué se descarta.")
	}
	return hecho(p, http.MethodPost, ruta+"/dismiss", nil, map[string]string{"reason": motivo}, func(struct{}) {
		p.di("Descartado %s. El descarte vale también para los siguientes envíos.", linea(id))
	})
}

func (p *peticion) analisisReabrir() error {
	ruta, id, err := p.hallazgoRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, ruta+"/reopen", nil, nil, func(struct{}) { p.di("Reabierto %s.", linea(id)) })
}
