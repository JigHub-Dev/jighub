package terminal

// Resultados de análisis (docs/diseno/RESULTADOS-DE-ANALISIS.md): enviar informes SARIF y de cobertura de un @N o de una
// versión de propuesta, verlos y descartar con motivo. Todo lo que trae un informe lo escribió quien lo envió: sale por linea().

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"jighub/internal/enclaro"
)

// Los del servidor (internal/analysis: MaxRaw y MaxBody): se comprueban antes de mandar nada.
const (
	maxInforme      = 32 << 20
	maxInformeViaja = 16 << 20
)

type informe struct {
	URL      string `json:"url"` // solo al enviarlo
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
	New       bool   `json:"new"`
	Dismissed *struct {
		By     string `json:"by"`
		Reason string `json:"reason"`
		Cause  string `json:"cause"`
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
		cuanto = porciento(x.LinesCovered, x.LinesTotal) + p.tr(" en ") + strconv.Itoa(x.Results) + " archivos"
	}
	fuera := ""
	if x.Omitted > 0 {
		fuera = strconv.Itoa(x.Omitted) + " fuera"
	}
	if x.Unplaced > 0 {
		fuera = partes(fuera, strconv.Itoa(x.Unplaced)+p.tr(" sin ruta del proyecto"))
	}
	p.di("%s", partes(linea(x.ID), "@"+n10(x.Tx), linea(x.Kind), linea(x.Tool), linea(x.Category), cuanto, fuera, vigente))
	if x.URL != "" {
		p.di("  %s", linea(x.URL))
	}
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
	destino, propuesta, err := p.destinoInforme(1, q)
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
	datos, err := p.enviar(http.MethodPost, base+destino+"/analysis/"+cual, q, cuerpo, map[string]string{
		"Content-Type": tipo, "Content-Encoding": "gzip",
		"Expect": "100-continue", // lo que se va a rechazar se sabe antes de mandar el informe
	})
	if err != nil {
		return err
	}
	if propuesta {
		return pintarRespuesta(p, datos, p.informesDePropuesta)
	}
	return pintarRespuesta(p, datos, pintar)
}

// destinoInforme lee «@N» o «propuesta:N@V» (la versión V de la propuesta N) y dice la ruta bajo el proyecto.
func (p *peticion) destinoInforme(i int, q url.Values) (ruta string, propuesta bool, err error) {
	resto, propuesta := strings.CutPrefix(p.args[i], "propuesta:")
	if !propuesta {
		tx, err := p.cambioArg(i)
		return "/changes/" + tx, false, err
	}
	num, version, ok := strings.Cut(resto, "@")
	if !ok {
		return "", true, uso("La versión que analizaste va detrás: propuesta:12@2.")
	}
	n, err := numero(strings.TrimPrefix(num, "#"), "El número de la propuesta")
	if err != nil {
		return "", true, err
	}
	v, err := numero(version, "La versión")
	if err != nil {
		return "", true, err
	}
	q.Set("version", n10(v))
	return "/proposals/" + n10(n), true, nil
}

type informesPropuesta struct {
	URL            string `json:"url"` // solo al enviarlos
	Version        int    `json:"version"`
	EarlierVersion int    `json:"earlier_version"`
	Reports        []struct {
		informe
		Findings []hallazgo `json:"findings"`
		Files    []cubierto `json:"files"`
	} `json:"reports"`
}

// informesDePropuesta pinta lo guardado sobre una versión de propuesta.
func (p *peticion) informesDePropuesta(x informesPropuesta) {
	if len(x.Reports) == 0 {
		p.di("La versión %d no tiene informes.", x.Version)
		if x.EarlierVersion > 0 {
			p.di("Los hay de una versión anterior, la %d: en «Archivos» se marcan los resultados de los archivos que siguen igual.", x.EarlierVersion)
		}
		return
	}
	for _, r := range x.Reports {
		cuanto := strconv.Itoa(r.Results) + " resultados"
		if r.Kind == "coverage" {
			cuanto = porciento(r.LinesCovered, r.LinesTotal) + p.tr(" en ") + strconv.Itoa(r.Results) + " archivos"
		}
		fuera := ""
		if r.Omitted > 0 {
			fuera = strconv.Itoa(r.Omitted) + p.tr(" fuera de la versión")
		}
		p.di("%s", partes("versión "+strconv.Itoa(x.Version), linea(r.Kind), linea(r.Tool), linea(r.Category), cuanto, fuera))
		for _, f := range r.Findings {
			donde := linea(f.Path)
			if donde != "" && f.Line > 0 {
				donde += ":" + strconv.Itoa(f.Line)
			}
			fresh := ""
			if f.New {
				fresh = "nuevo"
			}
			p.di("  %s", partes(linea(f.Level), linea(f.Severity), fresh, donde, linea(f.RuleID), linea(f.Message)))
		}
		for _, f := range r.Files {
			p.di("  %s", partes(linea(f.Path), porciento(int64(f.LinesCovered), int64(f.LinesTotal)), sinCubrir(f.Uncovered)))
		}
	}
	if x.URL != "" {
		p.di("%s", linea(x.URL))
	}
}

// sinCubrir son los tramos de líneas sin cubrir, o nada.
func sinCubrir(uncovered [][2]int32) string {
	if len(uncovered) == 0 {
		return ""
	}
	var tramos []string
	for _, t := range uncovered {
		s := strconv.Itoa(int(t[0]))
		if t[1] != t[0] {
			s += "-" + strconv.Itoa(int(t[1]))
		}
		tramos = append(tramos, s)
	}
	return "Sin cubrir: " + strings.Join(tramos, ", ")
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
		return uso("Falta --formato (go, lcov, cobertura, jacoco o clover).")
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

// analisisDeOrg es en qué proyectos de una organización hay algo abierto.
func (p *peticion) analisisDeOrg() error {
	base, err := p.orgBase()
	if err != nil {
		return err
	}
	for _, opcion := range []string{"propuesta", "cambio", "rango", "estado", "nivel", "gravedad", "ruta", "herramienta", "en"} {
		if p.valores[opcion] != "" {
			return uso("De una organización solo sale en qué proyectos hay algo abierto: para filtrar di organización/proyecto.")
		}
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	return lista(p, base+"/open-findings", q, "Nada abierto en los proyectos en los que puedes entrar cambios.", func(x struct {
		Project  string `json:"project"`
		Analysis int    `json:"analysis"`
		Critical int    `json:"analysis_critical"`
		High     int    `json:"analysis_high"`
		Secrets  int    `json:"secrets"`
		Alerts   int    `json:"dependency_alerts"`
		Grave    int    `json:"dependency_grave"`
	}) {
		p.di("%s", partes(linea(x.Project),
			strconv.Itoa(x.Analysis)+p.tr(" de análisis (")+strconv.Itoa(x.Critical)+p.tr(" críticos, ")+strconv.Itoa(x.High)+" altos)",
			strconv.Itoa(x.Secrets)+" claves filtradas",
			strconv.Itoa(x.Alerts)+p.tr(" avisos de dependencias (")+strconv.Itoa(x.Grave)+p.tr(" críticos o altos)")))
	})
}

func (p *peticion) analisisResultados() error {
	if !strings.Contains(p.args[0], "/") {
		return p.analisisDeOrg()
	}
	if v := p.valores["propuesta"]; v != "" {
		return p.analisisDePropuesta(v)
	}
	ruta, q, err := p.analisisConsulta(map[string]string{"estado": "state", "nivel": "level", "gravedad": "severity", "ruta": "path", "herramienta": "tool", "rango": "range", "en": "at"})
	if err != nil {
		return err
	}
	if p.marcas["seguridad"] {
		q.Set("security", "true")
	}
	if p.marcas["nuevos"] {
		q.Set("new", "true")
	}
	return lista(p, ruta+"/findings", q, "No hay resultados que cumplan eso.", func(x hallazgo) {
		donde := linea(x.Path)
		if donde != "" && x.Line > 0 {
			donde += ":" + strconv.Itoa(x.Line)
		}
		fresh := ""
		if x.New {
			fresh = "nuevo"
		}
		p.di("%s", partes(linea(x.ID), linea(x.Level), linea(x.Severity), fresh, donde, linea(x.Tool+" "+x.RuleID), "@"+n10(x.Tx), linea(x.Message)))
		if d := x.Dismissed; d != nil {
			p.di("  Descartado %s (%s): %s", arroba(d.By), linea(categoriaDescarte(d.Cause)), linea(d.Reason))
		}
	})
}

// analisisVer es en qué quedó un resultado; con --abrir-issue abre el suyo si no hay ninguno.
func (p *peticion) analisisVer() error {
	ruta, _, err := p.hallazgoRuta()
	if err != nil {
		return err
	}
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	type visto struct {
		Status    string    `json:"status"`
		Tool      string    `json:"tool"`
		RuleID    string    `json:"rule_id"`
		Path      string    `json:"path"`
		CheckedTx uint64    `json:"checked_tx"`
		Current   *hallazgo `json:"current"`
		Issue     struct {
			Existing []struct {
				Number int    `json:"number"`
				State  string `json:"state"`
				URL    string `json:"url"`
			} `json:"existing"`
			Title   string `json:"title"`
			Body    string `json:"body"`
			Refused string `json:"refused"`
		} `json:"issue"`
	}
	abrir := p.marcas["abrir-issue"]
	var x visto
	if err := leer(p, ruta, nil, func(v visto) {
		x = v
		estado := "Sigue abierto"
		switch {
		case v.Status == "dismissed":
			estado = "Descartado"
		case v.Status == "fixed" && v.CheckedTx == 0:
			estado = p.tr("No hay informe vigente para saber si quedó arreglado")
		case v.Status == "fixed":
			estado = p.tr("Ya no sale (arreglado, o el archivo cambió de nombre)")
		}
		p.di("%s", partes(estado, "@"+n10(v.CheckedTx), linea(v.Tool+" "+v.RuleID), linea(v.Path)))
		if f := v.Current; f != nil {
			p.di("  línea %d: %s", f.Line, linea(f.Message))
		}
		if v.Status != "fixed" && v.Status != "dismissed" {
			p.di("  Un arreglo posterior a ese @N no cuenta hasta que llegue un informe nuevo («analisis sarif», o el de tu CI).")
			p.di("  Descartarlo es de quien mantiene el proyecto: %s", p.paginaWeb("analisis"))
		}
		for _, i := range v.Issue.Existing {
			p.di("  Issue #%d (%s) %s", i.Number, linea(enclaro.M(i.State)), linea(i.URL))
		}
		if len(v.Issue.Existing) == 0 && v.Issue.Refused != "" {
			p.di("  Sin issue: %s", linea(v.Issue.Refused))
		}
		if v.Issue.Body != "" && !abrir {
			p.di("  No tiene issue: ábrelo con --abrir-issue.")
		}
	}); err != nil || !abrir || x.Issue.Body == "" { // con --json no se lee x: no se abre nada
		return err
	}
	return hecho(p, http.MethodPost, base+"/issues", nil, map[string]string{"title": x.Issue.Title, "body": x.Issue.Body}, func(i struct {
		Number int    `json:"number"`
		URL    string `json:"url"`
	}) {
		p.di("Abierto el issue #%d %s", i.Number, linea(i.URL))
	})
}

func (p *peticion) analisisCubierto() error {
	ruta, q, err := p.analisisConsulta(map[string]string{"ruta": "path", "herramienta": "tool", "rango": "range"})
	if err != nil {
		return err
	}
	if p.marcas["cambiadas"] {
		if q.Get("tx") == "" {
			return uso("--cambiadas va con --cambio")
		}
		q.Set("changed", "true")
	}
	return lista(p, ruta+"/coverage", q, "No hay cobertura de eso.", func(x cubierto) {
		p.di("%s", partes(linea(x.Path), porciento(int64(x.LinesCovered), int64(x.LinesTotal)), "@"+n10(x.Tx), linea(x.Format), linea(x.Category)))
		if s := sinCubrir(x.Uncovered); s != "" {
			p.di("  %s", s)
		}
	})
}

// analisisDePropuesta es lo enviado sobre la versión actual de una propuesta: resultados y cobertura juntos.
func (p *peticion) analisisDePropuesta(numeroDe string) error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	n, err := numero(strings.TrimPrefix(numeroDe, "#"), "--propuesta")
	if err != nil {
		return err
	}
	datos, err := p.enviar(http.MethodGet, base+"/proposals/"+n10(n)+"/analysis", nil, nil, nil)
	if err != nil {
		return err
	}
	return pintarRespuesta(p, datos, p.informesDePropuesta)
}

func (p *peticion) analisisBorrar() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	id, err := p.idArg(1)
	if err != nil {
		return err
	}
	return hecho(p, http.MethodDelete, base+"/analysis/reports/"+id, nil, nil, func(struct{}) { p.di("Borrado el informe %s.", linea(id)) })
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
	cuerpo := map[string]any{"reason": motivo}
	if c, hay := p.valores["categoria"]; hay {
		codigo, vale := categoriasDescarte[c]
		if !vale {
			return uso("--categoria es falso-positivo, no-se-arregla, pruebas, riesgo u otro.")
		}
		cuerpo["cause"] = codigo
	}
	if len(p.args) == 2 {
		return hecho(p, http.MethodPost, ruta+"/dismiss", nil, cuerpo, func(struct{}) {
			p.di("Descartado %s. El descarte vale también para los siguientes envíos.", linea(id))
		})
	}
	ids := make([]string, 0, len(p.args)-1)
	for i := 1; i < len(p.args); i++ {
		uno, err := p.idArg(i)
		if err != nil {
			return err
		}
		ids = append(ids, uno)
	}
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	cuerpo["ids"] = ids
	return hecho(p, http.MethodPost, base+"/analysis/findings/dismiss", nil, cuerpo, func(x struct {
		Dismissed int `json:"dismissed"`
	}) {
		p.di("Descartados %d. El descarte vale también para los siguientes envíos.", x.Dismissed)
	})
}

// categoriasDescarte son las de --categoria y su código en la API.
var categoriasDescarte = map[string]string{"falso-positivo": "false_positive", "no-se-arregla": "wont_fix", "pruebas": "used_in_tests",
	"riesgo": "accepted_risk", "otro": "other"}

func categoriaDescarte(codigo string) string {
	for nombre, c := range categoriasDescarte {
		if c == codigo {
			return nombre
		}
	}
	return codigo
}

func (p *peticion) analisisReabrir() error {
	ruta, id, err := p.hallazgoRuta()
	if err != nil {
		return err
	}
	return hecho(p, http.MethodPost, ruta+"/reopen", nil, nil, func(struct{}) { p.di("Reabierto %s.", linea(id)) })
}
