package terminal

// Moverse por el código por símbolos: buscar definiciones, el esquema de un archivo, de un nombre dónde está definido y quién
// lo usa en este proyecto, y quién lo usa en los demás. Lo mismo que search_symbols, file_outline, find_symbol y symbol_uses
// de /mcp; permisos y topes son los de /api/v1.

import (
	"net/url"
	"strconv"
	"strings"

	"jighub/internal/firmado"
)

func ordenesSimbolos() []orden {
	return []orden{
		{ruta: "buscar-simbolos", args: "<nombre>", opts: "[--tipo T] [--lenguaje L] [--prefijo] [--org O] [--en org/proyecto] [--despues C]", n: 1,
			valores: []string{"tipo", "lenguaje", "org", "en", "despues"}, marcas: []string{"prefijo"}, hacer: (*peticion).buscarSimbolos,
			ayuda: "Dónde está definido un nombre (o parte de él) en todos los proyectos que puedes leer, para cuando no sabes en cuál.\nDespués: «simbolo» con ese proyecto.\nEjemplo: jh buscar-simbolos AbrirTronco --tipo func"},
		{ruta: "simbolos", args: "<org/proyecto> <texto>", opts: "[--tipo T] [--lenguaje L] [--prefijo] [--cambio @N] [--tronco T] [--limite N]", n: 2,
			valores: []string{"tipo", "lenguaje", "cambio", "tronco", "limite"}, marcas: []string{"prefijo"}, hacer: (*peticion).simbolos,
			ayuda: "Las definiciones del proyecto cuyo nombre contiene el texto (con --prefijo, empieza por él). --tipo es func, method, type,\nstruct, interface, class, enum, trait, const, var, module, macro o templ; --lenguaje, go, typescript, python, rust...\nEjemplo: jh simbolos acme/api Abrir --tipo func --limite 20"},
		{ruta: "esquema", args: "<org/proyecto> <archivo>", opts: "[--cambio @N] [--tronco T]", n: 2, valores: []string{"cambio", "tronco"}, hacer: (*peticion).esquema,
			ayuda: "Las funciones y tipos de un archivo con su línea y firma. Gasta mucho menos que leerlo entero: luego «archivo ver» con el\ntramo que haga falta.\nEjemplo: jh esquema acme/api internal/server.go"},
		{ruta: "simbolo", args: "<org/proyecto> <nombre>", opts: "[--ruta R] [--linea N] [--cambio @N] [--tronco T] [--sin-usos]", n: 2, valores: []string{"ruta", "linea", "cambio", "tronco"}, marcas: []string{"sin-usos"}, hacer: (*peticion).simbolo,
			ayuda: "Dónde está definido un nombre exacto, quién lo cambió por última vez y por qué, y dónde se usa en el proyecto.\n--ruta es el archivo desde el que preguntas: ordena por cercanía. Con --linea, un método sobre un valor de tipo conocido va\nprimero y marcado.\nEjemplo: jh simbolo acme/api AbrirTronco --sin-usos"},
		{ruta: "llamadas", args: "<org/proyecto> <nombre>", opts: "[--ruta R] [--linea N] [--a-que] [--cambio @N] [--tronco T]", n: 2, valores: []string{"ruta", "linea", "cambio", "tronco"}, marcas: []string{"a-que"}, hacer: (*peticion).llamadas,
			ayuda: "Quién llama a una función o, con --a-que, a qué llama ella, un nivel: para seguir, repite con el nombre de una entrada.\n«posible» es que no se puede asegurar, y dice por qué. --ruta y --linea eligen la definición si hay varias.\nEjemplo: jh llamadas acme/api AbrirTronco --a-que"},
		{ruta: "definicion", args: "<org/proyecto> <archivo> <nombre>", opts: "[--linea N] [--cambio @N] [--org O] [--en org/proyecto] [--despues C]", n: 3,
			valores: []string{"linea", "cambio", "org", "en", "despues"}, hacer: (*peticion).definicion,
			ayuda: "De un nombre que ese archivo importa, su definición en otro proyecto que puedes leer. --linea es la línea en la que está;\n--org y --en acotan dónde mirar. Para lo definido en el propio proyecto, «simbolo»."},
		{ruta: "afectados", args: "<org/proyecto>", opts: "[--cambio @N] [--propuesta N] [--org O] [--en org/proyecto] [--despues C]", n: 1,
			valores: []string{"cambio", "propuesta", "org", "en", "despues"}, hacer: (*peticion).afectados,
			ayuda: "Qué definiciones públicas quita, mueve o cambia un @N (--cambio) o una propuesta (--propuesta) y qué otros proyectos\nque puedes leer las usan. --org y --en acotan dónde mirar."},
		{ruta: "usos", args: "<org/proyecto> <nombre>", opts: "[--ruta R] [--linea N] [--org O] [--en org/proyecto] [--despues C]", n: 2,
			valores: []string{"ruta", "linea", "org", "en", "despues"}, hacer: (*peticion).usos,
			ayuda: "Quién usa una función o un tipo de ese proyecto desde los demás proyectos que puedes leer, por sus importaciones.\n--ruta y --linea eligen la definición si hay varias; --org y --en acotan dónde mirar."},
	}
}

// cambioEn pone --cambio en la consulta como `ref`, y --tronco, donde la orden lo admite, como `trunk`.
func (p *peticion) cambioEn(q url.Values) error {
	if t := p.valores["tronco"]; t != "" {
		q.Set("trunk", t)
		if !p.json() {
			p.di("En el tronco %s (sus @N son de ese tronco):", linea(t))
		}
	}
	v, ok := p.valores["cambio"]
	if !ok {
		return nil
	}
	n, err := numero(strings.TrimPrefix(v, "@"), "--cambio")
	if err != nil {
		return err
	}
	q.Set("ref", n10(n))
	return nil
}

type simboloJSON struct {
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	Path  string `json:"path"`
	Line  int    `json:"line"`
	Scope string `json:"scope"`
	Sig   string `json:"sig"`
}

func (s simboloJSON) nombre() string {
	if s.Scope == "" {
		return linea(s.Name)
	}
	return linea(s.Scope + "." + s.Name)
}

type coberturaJSON struct {
	Pending   int `json:"pending"`
	Over      int `json:"over"`
	Skipped   int `json:"skipped"`
	Truncated int `json:"truncated"`
}

// cobertura dice lo que el índice no tiene: sin esto, «no hay más» podría no ser verdad.
func (p *peticion) cobertura(c coberturaJSON, incompleto bool) {
	var faltan []string
	for _, x := range []struct {
		n   int
		que string
	}{{c.Pending, p.tr("sin indexar todavía")}, {c.Over, p.tr("fuera por el tope del proyecto")}, {c.Skipped, p.tr("que no se indexan")}, {c.Truncated, p.tr("indexados solo en parte")}} {
		if x.n > 0 {
			faltan = append(faltan, strconv.Itoa(x.n)+" "+x.que)
		}
	}
	if len(faltan) > 0 {
		p.di("Ojo, archivos %s: puede faltar algo.", strings.Join(faltan, "; "))
	}
	if incompleto {
		p.di("El índice todavía no llega a este @N: vuelve a preguntar en unos segundos.")
	}
}

func (p *peticion) simbolos() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q, err := p.pagina()
	if err != nil {
		return err
	}
	if strings.TrimSpace(p.args[1]) == "" {
		return uso("Di el nombre que buscas, o parte de él.")
	}
	q.Set("q", p.args[1])
	if v := p.valores["tipo"]; v != "" {
		q.Set("kind", v)
	}
	if v := p.valores["lenguaje"]; v != "" {
		q.Set("lang", v)
	}
	if p.marcas["prefijo"] {
		q.Set("match", "prefix")
	}
	if err := p.cambioEn(q); err != nil {
		return err
	}
	return leer(p, base+"/symbols", q, func(x struct {
		Tx         uint64        `json:"tx"`
		Symbols    []simboloJSON `json:"symbols"`
		More       bool          `json:"more"`
		Index      coberturaJSON `json:"index"`
		Incomplete bool          `json:"incomplete"`
	}) {
		if len(x.Symbols) == 0 {
			p.di("Ninguna definición coincide en @%d.", x.Tx)
		}
		for _, s := range x.Symbols {
			p.di("%s", partes(linea(s.Path)+":"+strconv.Itoa(s.Line), linea(s.Kind), s.nombre(), linea(s.Sig)))
		}
		if x.More {
			p.di("Hay más: afina el texto o filtra con --tipo o --lenguaje.")
		}
		p.cobertura(x.Index, x.Incomplete)
	})
}

func (p *peticion) esquema() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{"path": {p.args[1]}}
	if err := p.cambioEn(q); err != nil {
		return err
	}
	return conPista(leer(p, base+"/symbols/outline", q, func(x struct {
		Tx        uint64        `json:"tx"`
		Skipped   string        `json:"skipped"`
		Truncated bool          `json:"truncated"`
		Symbols   []simboloJSON `json:"symbols"`
		Imports   []struct {
			Name   string `json:"name"`
			Line   int    `json:"line"`
			Path   string `json:"path"`
			Folder bool   `json:"folder"`
		} `json:"imports"`
	}) {
		if x.Skipped != "" {
			p.di("Este archivo no se indexa (%s).", linea(x.Skipped))
			return
		}
		if len(x.Symbols) == 0 {
			p.di("Sin funciones ni tipos en @%d.", x.Tx)
		}
		for _, s := range x.Symbols {
			p.di("%s", partes(strconv.Itoa(s.Line), linea(s.Kind), s.nombre(), linea(s.Sig)))
		}
		if x.Truncated {
			p.di("El archivo se indexó en parte: puede faltar alguno.")
		}
		titulo := p.tr("\nImporta de este proyecto (línea, importación, adónde lleva):")
		for _, im := range x.Imports {
			if im.Path == "" {
				continue
			}
			if titulo != "" {
				p.di("%s", titulo)
				titulo = ""
			}
			destino := linea(im.Path)
			if im.Folder {
				destino += "/"
			}
			p.di("%s", partes(strconv.Itoa(im.Line), linea(im.Name), destino))
		}
	}), p.pistaRuta(p.args[0], p.args[1]))
}

type cambioDeSimbolo struct {
	Tx        uint64 `json:"tx"`
	Agent     string `json:"agent"`
	Human     string `json:"human"`
	Motive    string `json:"motive"`
	WholeFile bool   `json:"whole_file"`
	firmado.Otros
}

func (c cambioDeSimbolo) texto(p *peticion) string {
	quien := c.Junto(arroba(c.Agent))
	if c.Human != "" && c.Human != c.Agent {
		quien += " (de " + linea(c.Human) + ")"
	}
	return partes("@"+n10(c.Tx), quien, p.motivoCorto(c.Motive))
}

func (p *peticion) simbolo() error {
	base, err := p.proyecto(0)
	if err != nil {
		return err
	}
	q := url.Values{"name": {p.args[1]}}
	if v := p.valores["ruta"]; v != "" {
		q.Set("path", v)
	}
	if v, ok := p.valores["linea"]; ok {
		n, err := numero(v, "--linea")
		if err != nil {
			return err
		}
		q.Set("line", n10(n))
	}
	if p.marcas["sin-usos"] {
		q.Set("references", "false")
	}
	if err := p.cambioEn(q); err != nil {
		return err
	}
	return leer(p, base+"/symbols/definition", q, func(x struct {
		Tx         uint64 `json:"tx"`
		Candidates []struct {
			simboloJSON
			Match      string           `json:"match"`
			LastChange *cambioDeSimbolo `json:"last_change"`
		} `json:"candidates"`
		Receiver *struct {
			Value string `json:"value"`
			Type  string `json:"type"`
		} `json:"receiver"`
		More       bool `json:"more"`
		References *struct {
			Files []struct {
				Path  string `json:"path"`
				Count int    `json:"count"`
				More  int    `json:"more"`
				Lines []struct {
					Line       int    `json:"line"`
					Text       string `json:"text"`
					Definition bool   `json:"definition"`
				} `json:"lines"`
			} `json:"files"`
			Total   int  `json:"total"`
			More    bool `json:"more"`
			Partial bool `json:"partial"`
		} `json:"references"`
		Index      coberturaJSON `json:"index"`
		Incomplete bool          `json:"incomplete"`
	}) {
		if len(x.Candidates) == 0 {
			p.di("Ninguna definición se llama así en @%d. Para buscar por parte del nombre, «simbolos».", x.Tx)
		}
		if len(x.Candidates) > 1 {
			p.di("%d candidatas en @%d (se compara el nombre, no los tipos):", len(x.Candidates), x.Tx)
		}
		for _, c := range x.Candidates {
			p.di("%s", partes(linea(c.Path)+":"+strconv.Itoa(c.Line), linea(c.Kind), c.nombre(), linea(c.Sig)))
			if x.Receiver != nil && c.Match != "" {
				como := p.tr("por el tipo de ")
				if c.Match != "sure" {
					como = p.tr("posible, por el tipo de ")
				}
				p.di("  %s%s (%s)", como, linea(x.Receiver.Value), linea(x.Receiver.Type))
			}
			if c.LastChange != nil {
				que := p.tr("cambiada en")
				if c.LastChange.WholeFile {
					que = p.tr("archivo cambiado en")
				}
				p.di("  %s %s", que, c.LastChange.texto(p))
			}
		}
		if x.More {
			p.di("Hay más definiciones con este nombre.")
		}
		if r := x.References; r != nil {
			if len(r.Files) > 0 {
				p.di("\nUsos: %d en %d archivos.", r.Total, len(r.Files))
			}
			for _, f := range r.Files {
				p.di("%s (%d)", linea(f.Path), f.Count)
				for _, l := range f.Lines {
					if !l.Definition { // ya van arriba
						p.di("  %d: %s", l.Line, linea(l.Text))
					}
				}
				if f.More > 0 {
					p.di("  (%d más en este archivo)", f.More)
				}
			}
			if r.More {
				p.di("Hay más usos: esto es una parte. Todas las líneas: jh buscar \"%s proyecto:%s\" --palabra --mayusculas", linea(p.args[1]), linea(p.args[0]))
			}
			if r.Partial {
				p.di("No se pudieron leer todos los usos a tiempo: vuelve a preguntar.")
			}
		}
		p.cobertura(x.Index, x.Incomplete)
	})
}

type lineaDeUso struct {
	Line int    `json:"line"`
	Text string `json:"text"`
}

func (p *peticion) usos() error {
	if _, err := p.proyecto(0); err != nil {
		return err
	}
	q := url.Values{"project": {p.args[0]}, "name": {p.args[1]}}
	if v := p.valores["ruta"]; v != "" {
		q.Set("path", v)
	}
	if v, ok := p.valores["linea"]; ok {
		n, err := numero(v, "--linea")
		if err != nil {
			return err
		}
		q.Set("line", n10(n))
	}
	for opcion, campo := range map[string]string{"org": "org", "en": "in", "despues": "after"} {
		if v := p.valores[opcion]; v != "" {
			q.Set(campo, v)
		}
	}
	return leer(p, "/api/v1/search/uses", q, func(x struct {
		Symbol struct {
			Path    string `json:"path"`
			Line    int    `json:"line"`
			Tx      uint64 `json:"tx"`
			Package string `json:"package"`
		} `json:"symbol"`
		Note     string `json:"note"`
		Projects []struct {
			Org     string `json:"org"`
			Project string `json:"project"`
			Tx      uint64 `json:"tx"`
			Files   []struct {
				Path      string       `json:"path"`
				Certainty string       `json:"certainty"`
				Why       []string     `json:"why"`
				Imports   []lineaDeUso `json:"imports"`
				Lines     []lineaDeUso `json:"lines"`
				Count     int          `json:"count"`
			} `json:"files"`
			MoreFiles int  `json:"more_files"`
			Partial   bool `json:"partial"`
			Pending   int  `json:"pending"`
		} `json:"projects"`
		Unsearched []struct {
			Org     string `json:"org"`
			Project string `json:"project"`
			Reason  string `json:"reason"`
		} `json:"unsearched"`
		Searched int    `json:"searched"`
		Stopped  string `json:"stopped"`
		Next     string `json:"next"`
	}) {
		if x.Note != "" {
			p.di("No se buscó. %s", linea(x.Note))
			return
		}
		p.di("Definido en %s:%d (@%d). Se importa: %s", linea(x.Symbol.Path), x.Symbol.Line, x.Symbol.Tx, linea(x.Symbol.Package))
		if len(x.Projects) == 0 {
			p.di("Sin usos en los %d proyectos mirados.", x.Searched)
		} else {
			p.di("Lo usan %d de los %d proyectos mirados.", len(x.Projects), x.Searched)
		}
		for _, pr := range x.Projects {
			p.di("\n%s/%s @%d", linea(pr.Org), linea(pr.Project), pr.Tx)
			for _, f := range pr.Files {
				certeza := "seguro"
				if f.Certainty != "sure" {
					certeza = "posible (" + linea(strings.Join(f.Why, "; ")) + ")"
				}
				p.di("%s: %d uso(s), %s", linea(f.Path), f.Count, certeza)
				for _, l := range f.Imports {
					p.di("  importa %d: %s", l.Line, linea(l.Text))
				}
				for _, l := range f.Lines {
					p.di("  %d: %s", l.Line, linea(l.Text))
				}
			}
			if pr.MoreFiles > 0 {
				p.di("(%d archivos más con usos)", pr.MoreFiles)
			}
			if pr.Partial {
				p.di("(no se miraron todos sus archivos)")
			}
			if pr.Pending > 0 {
				p.di("(%d archivos aún sin indexar)", pr.Pending)
			}
		}
		if len(x.Unsearched) > 0 {
			p.di("\nSin mirar:")
			for _, u := range x.Unsearched {
				p.di("  %s/%s: %s", linea(u.Org), linea(u.Project), linea(u.Reason))
			}
		}
		if x.Stopped != "" {
			p.di("No se llegó a todos los proyectos (%s).", linea(x.Stopped))
		}
		if x.Next != "" {
			p.di("Quedan proyectos: --despues %s", linea(x.Next))
		}
	})
}

func (p *peticion) definicion() error {
	if _, err := p.proyecto(0); err != nil {
		return err
	}
	q := url.Values{"project": {p.args[0]}, "path": {p.args[1]}, "name": {p.args[2]}}
	if v, ok := p.valores["linea"]; ok {
		n, err := numero(v, "--linea")
		if err != nil {
			return err
		}
		q.Set("line", n10(n))
	}
	for opcion, campo := range map[string]string{"org": "org", "en": "in", "despues": "after"} {
		if v := p.valores[opcion]; v != "" {
			q.Set(campo, v)
		}
	}
	if err := p.cambioEn(q); err != nil {
		return err
	}
	return leer(p, "/api/v1/search/definition", q, func(x struct {
		Note        string `json:"note"`
		Definitions []struct {
			simboloJSON
			Org        string           `json:"org"`
			Project    string           `json:"project"`
			Tx         uint64           `json:"tx"`
			Package    string           `json:"package"`
			Certainty  string           `json:"certainty"`
			Why        []string         `json:"why"`
			Imports    []lineaDeUso     `json:"imports"`
			LastChange *cambioDeSimbolo `json:"last_change"`
		} `json:"definitions"`
		Unsearched []struct {
			Org     string `json:"org"`
			Project string `json:"project"`
			Reason  string `json:"reason"`
		} `json:"unsearched"`
		Searched int    `json:"searched"`
		Stopped  string `json:"stopped"`
		Next     string `json:"next"`
	}) {
		if x.Note != "" {
			p.di("No se buscó. %s", linea(x.Note))
			return
		}
		if len(x.Definitions) == 0 {
			p.di("No se encontró en los %d proyectos mirados.", x.Searched)
		}
		for _, d := range x.Definitions {
			certeza := "seguro"
			if d.Certainty != "sure" {
				certeza = "posible (" + linea(strings.Join(d.Why, "; ")) + ")"
			}
			p.di("%s/%s @%d: %s", linea(d.Org), linea(d.Project), d.Tx, certeza)
			p.di("  %s", partes(linea(d.Path)+":"+strconv.Itoa(d.Line), linea(d.Kind), d.nombre(), linea(d.Sig)))
			if d.Package != "" {
				p.di("  se importa como %s", linea(d.Package))
			}
			for _, l := range d.Imports {
				p.di("  importa %d: %s", l.Line, linea(l.Text))
			}
			if d.LastChange != nil {
				p.di("  último cambio %s", d.LastChange.texto(p))
			}
		}
		if len(x.Unsearched) > 0 {
			p.di("\nSin mirar:")
			for _, u := range x.Unsearched {
				p.di("  %s/%s: %s", linea(u.Org), linea(u.Project), linea(u.Reason))
			}
		}
		if x.Stopped != "" {
			p.di("No se llegó a todos los proyectos (%s).", linea(x.Stopped))
		}
		if x.Next != "" {
			p.di("Quedan proyectos: --despues %s", linea(x.Next))
		}
	})
}
