package terminal

// «jh cambio resumen» y «jh propuesta resumen»: el resumen de revisión (internal/api/resumen_revision.go) en pocas líneas, con
// lo que tiene señales de riesgo delante.

import (
	"cmp"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

func ordenesResumenRevision() []orden {
	return []orden{
		{ruta: "cambio resumen", args: "<org/proyecto> <@N>", opts: "[--desde @M] [--tronco T]", n: 2, valores: []string{"desde", "tronco"}, hacer: (*peticion).cambioResumen,
			ayuda: "Para revisar sin leer el diff entero: por archivo, líneas, definiciones añadidas, quitadas, con otra firma o cambiadas por dentro\ny señales de riesgo (zona protegida, código sin pruebas, pruebas quitadas, caracteres ocultos, binario, candado, generado).\nCon --desde, todo lo que cambió de @M a @N; entre troncos, di el tronco en cada punto: cambio resumen o/p v2@5 --desde v1@12.\nDespués: cambio ver --diff --archivo RUTA."},
		{ruta: "propuesta resumen", args: "<org/proyecto> <número>", opts: "[--desde VERSIÓN|revision]", n: 2, valores: []string{"desde"}, hacer: (*peticion).propuestaResumen,
			ayuda: "Lo mismo que «cambio resumen», de la versión actual de una propuesta contra su base.\nCon --desde, solo lo que cambió desde esa versión o desde tu revisión. Después: propuesta diff --desde."},
	}
}

// Las señales, de más a menos urgente, y cómo se dicen.
var senalesRevision = []struct{ codigo, dice string }{
	{"zone", "zona protegida"},
	{"policy", "cambia cómo se prueba o revisa"},
	{"no_tests", "sin pruebas"},
	{"test_removed", "quita pruebas"},
	{"hidden_chars", "caracteres ocultos"},
	{"binary", "binario"},
	{"lockfile", "candado de dependencias"},
	{"generated", "generado"},
	{"not_analyzed", "sin mirar por dentro"},
}

type archivoResumen struct {
	Path        string   `json:"path"`
	OldPath     string   `json:"old_path"`
	Op          string   `json:"op"`
	Added       int      `json:"added"`
	Removed     int      `json:"removed"`
	Risks       []string `json:"risks"`
	Definitions []struct {
		What    string `json:"what"`
		Name    string `json:"name"`
		Scope   string `json:"scope"`
		Public  bool   `json:"public"`
		Line    int    `json:"line"`
		OldLine int    `json:"old_line"`
		Sig     string `json:"sig"`
		NewSig  string `json:"new_sig"`
		MovedTo string `json:"moved_to"`
	} `json:"definitions"`
	MoreDefinitions int      `json:"more_definitions"`
	Zones           []string `json:"zones"`
	Owners          []string `json:"owners"`
	NotAnalyzed     string   `json:"not_analyzed"`
	Mixed           bool     `json:"mixed"`
}

type resumenRevision struct {
	Version       int              `json:"version"`
	Since         int              `json:"since"`
	FilesTotal    int              `json:"files_total"`
	Added         int              `json:"added"`
	Removed       int              `json:"removed"`
	Risks         map[string]int   `json:"risks"`
	Files         []archivoResumen `json:"files"`
	OmittedFiles  int              `json:"omitted_files"`
	ZonesUnknown  string           `json:"zones_unknown"`
	OwnersUnknown string           `json:"owners_unknown"`
	Truncated     []string         `json:"truncated"`
}

func (p *peticion) cambioResumen() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	// Entre troncos cada punto lleva el suyo, como en «cambio parche»: `v2@5 --desde v1@3`.
	punto := p.args[1]
	troncoHasta, _, cruzado := strings.Cut(punto, "@")
	cruzado = cruzado && troncoHasta != ""
	if cruzado {
		p.args[1] = punto[len(troncoHasta):]
	}
	tx, err := p.cambioArg(1)
	if err != nil {
		return err
	}
	if cruzado && p.valores["desde"] == "" {
		return uso("Con un tronco en el cambio, di también de dónde parte: --desde tronco@M.")
	}
	q := url.Values{}
	if v := p.valores["tronco"]; v != "" {
		q.Set("trunk", v)
	}
	ruta, que := base+"/changes/"+tx+"/review-summary", "@"+tx
	if v := p.valores["desde"]; v != "" {
		troncoDesde, n, con := strings.Cut(v, "@")
		if con && troncoDesde != "" {
			q.Set("from_trunk", troncoDesde)
			v = n
		}
		if cruzado {
			q.Set("to_trunk", troncoHasta)
		}
		from, err := numero(strings.TrimPrefix(v, "@"), "--desde")
		if err != nil {
			return err
		}
		ruta = base + "/compare/review-summary"
		q.Set("from", strconv.FormatUint(from, 10))
		q.Set("to", tx)
		que = linea(q.Get("from_trunk")) + "@" + strconv.FormatUint(from, 10) + ".." + linea(q.Get("to_trunk")) + "@" + tx
	}
	return leer(p, ruta, q, func(x resumenRevision) { p.pintarResumenRevision(que, x) })
}

func (p *peticion) propuestaResumen() error {
	ruta, err := p.propuestaRuta()
	if err != nil {
		return err
	}
	que := "propuesta #" + strings.TrimPrefix(p.args[1], "#")
	q := url.Values{}
	if err := p.desdeVersion(q); err != nil {
		return err
	}
	return leer(p, ruta+"/review-summary", q, func(x resumenRevision) { p.pintarResumenRevision(linea(que), x) })
}

// urgencia es la posición de la señal más urgente de un archivo; sin señales, el último.
func urgencia(risks []string) int {
	for i, s := range senalesRevision {
		if slices.Contains(risks, s.codigo) {
			return i
		}
	}
	return len(senalesRevision)
}

func (p *peticion) pintarResumenRevision(que string, x resumenRevision) {
	if x.Since > 0 {
		if x.Since == x.Version {
			p.di("%s: no cambió nada, la versión %d es la actual.", que, x.Version)
			return
		}
		que += p.tr(" (de la versión ") + strconv.Itoa(x.Since) + p.tr(" a la ") + strconv.Itoa(x.Version) + ")"
	}
	var senales []string
	for _, s := range senalesRevision {
		if n := x.Risks[s.codigo]; n > 0 {
			senales = append(senales, s.dice+" "+strconv.Itoa(n))
		}
	}
	p.di("%s: %d archivo(s), +%d -%d. Señales (archivos): %s.", que, x.FilesTotal, x.Added, x.Removed, cmp.Or(strings.Join(senales, ", "), "ninguna"))
	if x.ZonesUnknown != "" {
		p.di("Zonas sin saber: %s.", linea(x.ZonesUnknown))
	}
	if x.OwnersUnknown != "" {
		p.di("Responsables sin saber: %s.", linea(x.OwnersUnknown))
	}
	files := slices.Clone(x.Files)
	slices.SortStableFunc(files, func(a, b archivoResumen) int { return cmp.Compare(urgencia(a.Risks), urgencia(b.Risks)) })
	for _, f := range files {
		p.pintarArchivoResumen(f)
	}
	for _, v := range x.Truncated {
		p.di("Recortado: %s", linea(v))
	}
	if x.OmittedFiles > 0 {
		p.di("Y %d archivo(s) más sin fila.", x.OmittedFiles)
	}
}

func (p *peticion) pintarArchivoResumen(f archivoResumen) {
	cabeza := linea(f.Path)
	if f.OldPath != "" {
		cabeza = linea(f.OldPath) + " -> " + cabeza
	}
	var marcas []string
	for _, s := range senalesRevision {
		if !slices.Contains(f.Risks, s.codigo) {
			continue
		}
		marca := s.dice
		switch s.codigo {
		case "zone":
			marca += " " + linea(strings.Join(f.Zones, ", "))
		case "not_analyzed":
			marca += ": " + linea(f.NotAnalyzed)
		}
		marcas = append(marcas, marca)
	}
	if len(marcas) > 0 {
		marcas = []string{"[" + strings.Join(marcas, "; ") + "]"}
	}
	if f.Mixed {
		marcas = append(marcas, p.tr("el tronco también lo cambió: puede traer líneas y definiciones ajenas"))
	}
	if len(f.Owners) > 0 {
		marcas = append(marcas, "responsables: "+linea(strings.Join(f.Owners, ", ")))
	}
	p.di("%s", partes(append([]string{cabeza, linea(f.Op), "+" + strconv.Itoa(f.Added) + " -" + strconv.Itoa(f.Removed)}, marcas...)...))
	var nuevas, dentro []string
	for _, d := range f.Definitions {
		nombre := linea(d.Name)
		if d.Scope != "" {
			nombre = linea(d.Scope) + "." + nombre
		}
		donde := ":" + strconv.Itoa(cmp.Or(d.Line, d.OldLine))
		publica := ""
		if d.Public {
			publica = p.tr(" (pública)")
		}
		switch d.What {
		case "added":
			nuevas = append(nuevas, nombre+donde)
		case "changed":
			if d.MovedTo != "" {
				donde += p.tr(" en ") + linea(d.MovedTo)
			}
			dentro = append(dentro, nombre+donde)
		case "removed":
			p.di("  quitada%s: %s (antes :%d) %s", publica, nombre, d.OldLine, linea(d.Sig))
		case "moved":
			p.di("  movida%s: %s a %s%s", publica, nombre, linea(d.MovedTo), donde)
		case "signature":
			p.di("  firma%s: %s%s %s => %s", publica, nombre, donde, linea(d.Sig), linea(d.NewSig))
		}
	}
	if len(dentro) > 0 {
		p.di("  cambiadas por dentro: %s", strings.Join(dentro, ", "))
	}
	if len(nuevas) > 0 {
		p.di("  añadidas: %s", strings.Join(nuevas, ", "))
	}
	if f.MoreDefinitions > 0 {
		p.di("  … y %d definiciones más", f.MoreDefinitions)
	}
}
