package terminal

import (
	"net/url"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/firmado"
)

// Los proyectos que puedes ver y la búsqueda en el código de todos ellos.

func (p *peticion) proyectos() error {
	q, err := p.pagina()
	if err != nil {
		return err
	}
	type proyecto struct {
		Org         string `json:"org"`
		Slug        string `json:"slug"`
		Description string `json:"description"`
		Visibility  string `json:"visibility"`
		Role        string `json:"role"`
	}
	return listaDeLoMio(p, "/api/v1/projects", q, "No ves ningún proyecto. Sube un repositorio de git con «jh subir .», crea uno vacío con «jh proyecto crear org/nombre» o pide a quien\nadministra una organización un enlace de invitación.\nSi ya tienes uno, ábrelo en el navegador y pulsa Aceptar: crear la cuenta no lo acepta. A un agente le da acceso quien responde por él: pídele un rol en el proyecto para tu usuario («jh quien» dice quién eres y quién responde).\nSi es de una organización que exige inicio de sesión único (SSO), autoriza además este token en la web, en /orgs/<identificador>/autorizaciones.", func(x proyecto) {
		p.di("%s", partes(linea(x.Org)+"/"+linea(x.Slug), p.enClaroVisibilidad(x.Visibility), p.enClaroRol(x.Role), linea(x.Description)))
	})
}

func (p *peticion) buscar() error {
	texto := p.args[0]
	// --proyecto y --ruta son los filtros proyecto: y ruta: del texto, sin tener que escribirlos dentro de las comillas.
	for _, opcion := range []string{"proyecto", "ruta"} { // en este orden, siempre
		v := p.valores[opcion]
		if v == "" {
			continue
		}
		if strings.ContainsAny(v, " \t\n\"") {
			return uso("--" + opcion + " no lleva espacios ni comillas.")
		}
		texto += " " + opcion + ":" + v
	}
	recorte, err := p.recorteDeBusqueda()
	if err != nil {
		return err
	}
	q := url.Values{"q": {texto}}
	for marca, nombre := range map[string]string{"regex": "regex", "mayusculas": "case", "palabra": "word"} {
		if p.marcas[marca] {
			q.Set(nombre, "true")
		}
	}
	if v := p.valores["despues"]; v != "" {
		q.Set("after", v)
	}
	if v := p.valores["cambio"]; v != "" {
		q.Set("ref", v)
	}
	if p.marcas["nombres"] {
		if p.valores["contexto"] != "" || p.valores["limite"] != "" {
			return uso("--nombres no vale con --contexto ni --limite.")
		}
		return p.buscarNombres(q)
	}
	if v := p.valores["saltar"]; v != "" {
		n, err := numero(v, "--saltar")
		if err != nil {
			return err
		}
		q.Set("skip", n10(n))
	}
	type renglon struct {
		Line  int    `json:"line"`
		Text  string `json:"text"`
		Match bool   `json:"match"`
	}
	return leerRecortado(p, "/api/v1/search/code", q, recorte, func(x struct {
		Projects []struct {
			Org     string `json:"org"`
			Project string `json:"project"`
			Tx      uint64 `json:"tx"`
			Trunk   string `json:"trunk"`
			Files   []struct {
				Path    string    `json:"path"`
				Matches int       `json:"matches"`
				Lines   []renglon `json:"lines"`
				Last    *struct {
					Tx     uint64 `json:"tx"`
					Agent  string `json:"agent"`
					Motive string `json:"motive"`
					firmado.Otros
				} `json:"last"`
			} `json:"files"`
			MoreFiles int `json:"more_files"`
			NextSkip  int `json:"next_skip"`
		} `json:"projects"`
		Unsearched []struct {
			Org     string `json:"org"`
			Project string `json:"project"`
		} `json:"unsearched"`
		Matches int    `json:"matches"`
		Next    string `json:"next"`
		Hint    string `json:"hint"`
		Limited bool   `json:"limited"` // lo pone el recorte de --limite
	}) {
		contexto := p.valores["contexto"] != "" && p.valores["contexto"] != "0"
		for _, pr := range x.Projects {
			donde := linea(pr.Org) + "/" + linea(pr.Project)
			p.di("%s (%s@%d)", donde, linea(pr.Trunk), pr.Tx)
			for _, f := range pr.Files {
				if p.marcas["solo-archivos"] {
					p.di("  %s (%d)", linea(f.Path), f.Matches)
					continue
				}
				if u := f.Last; u != nil {
					p.di("  %s  %s", linea(f.Path), partes(p.tr("último: @")+n10(u.Tx), linea(u.Junto(u.Agent)), p.motivoCorto(u.Motive)))
				}
				anterior := 0
				for _, l := range f.Lines {
					switch {
					case contexto:
						// Como grep: «:» en la que coincide, «-» en las de alrededor y «--» donde se salta. La sangría se respeta.
						if anterior > 0 && l.Line > anterior+1 {
							p.di("  --")
						}
						marca := "-"
						if l.Match {
							marca = ":"
						}
						p.di("  %s%s%d%s %s", linea(f.Path), marca, l.Line, marca, strings.ReplaceAll(l.Text, "\n", " "))
						anterior = l.Line
					case l.Match:
						p.di("  %s:%d: %s", linea(f.Path), l.Line, linea(strings.TrimSpace(l.Text)))
					}
				}
			}
			switch {
			case pr.NextSkip > 0:
				p.di("  y %d archivos más: --saltar %d", pr.MoreFiles, pr.NextSkip)
			case pr.MoreFiles > 0:
				p.di("  y %d archivos más: añade proyecto:%s", pr.MoreFiles, donde)
			}
		}
		if x.Matches == 0 {
			p.di("Nada coincide en lo que se miró.")
			if x.Hint != "" {
				p.di("%s", linea(x.Hint))
			}
		}
		if len(x.Unsearched) > 0 {
			p.di("Sin mirar: %d proyectos.", len(x.Unsearched))
		}
		if x.Next != "" {
			p.di("Para seguir: --despues %s", linea(x.Next))
		}
		if x.Limited {
			p.di("Cortado por --limite: acota con --proyecto o --ruta, mira --solo-archivos o sube el límite.")
		}
	})
}

// recorteDeBusqueda deja de la respuesta lo que piden --contexto, --solo-archivos y --limite; sin ninguno, va entera.
func (p *peticion) recorteDeBusqueda() (func(map[string]any) error, error) {
	contexto, limite := -1, 0
	if v, ok := p.valores["contexto"]; ok {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > 2 {
			return nil, uso("--contexto va de 0 a 2 líneas a cada lado; para ver más, «archivo ver org/proyecto ruta:desde-hasta».")
		}
		contexto = n
	}
	if v := p.valores["limite"]; v != "" {
		n, err := numero(v, "--limite")
		if err != nil {
			return nil, err
		}
		limite = int(n)
	}
	soloArchivos := p.marcas["solo-archivos"]
	if contexto < 0 && limite == 0 && !soloArchivos {
		return nil, nil
	}
	return func(v map[string]any) error {
		recortaBusqueda(v, contexto, limite, soloArchivos)
		return nil
	}, nil
}

// recortaBusqueda aplica el recorte: contexto (-1: el del servidor) son las líneas a cada lado de una coincidencia, y limite
// (0: sin él) las coincidencias que se enseñan, o los archivos con soloArchivos.
func recortaBusqueda(v map[string]any, contexto, limite int, soloArchivos bool) {
	quedan, cortado := limite, false
	proyectos, _ := v["projects"].([]any)
	dentro := []any{}
	for _, x := range proyectos {
		pr, ok := x.(map[string]any)
		if !ok {
			continue
		}
		archivos, _ := pr["files"].([]any)
		suyos := []any{}
		for _, a := range archivos {
			f, ok := a.(map[string]any)
			if !ok {
				continue
			}
			if limite > 0 && quedan == 0 {
				cortado = true
				break
			}
			lineas, _ := f["lines"].([]any)
			if soloArchivos {
				delete(f, "lines")
				quedan--
				suyos = append(suyos, f)
				continue
			}
			var vistas []int // las líneas que coinciden y se enseñan
			for _, l := range lineas {
				m, _ := l.(map[string]any)
				if m["match"] != true {
					continue
				}
				if limite > 0 && quedan == 0 {
					cortado = true
					break
				}
				quedan--
				vistas = append(vistas, entero(m["line"]))
			}
			if contexto >= 0 || limite > 0 {
				cerca := contexto
				if cerca < 0 {
					cerca = 2 // el contexto que manda el servidor
				}
				queda := []any{}
				for _, l := range lineas {
					m, _ := l.(map[string]any)
					n := entero(m["line"])
					if slices.ContainsFunc(vistas, func(c int) bool { return n >= c-cerca && n <= c+cerca }) {
						queda = append(queda, l)
					}
				}
				f["lines"] = queda
			}
			suyos = append(suyos, f)
		}
		if len(suyos) > 0 {
			pr["files"] = suyos
			dentro = append(dentro, pr)
		}
		if cortado {
			delete(pr, "next_skip") // saltaría lo que se cortó
		}
	}
	v["projects"] = dentro
	if cortado {
		v["limited"] = true
		delete(v, "next")
	}
}

// buscarNombres es «buscar --nombres»: en qué proyectos hay un archivo con ese nombre.
func (p *peticion) buscarNombres(q url.Values) error {
	for _, k := range []string{"regex", "case", "word", "ref"} {
		if q.Has(k) {
			return uso("--nombres no vale con --regex, --mayusculas, --palabra ni --cambio (para un archivo de un @N, «buscar-archivos»)")
		}
	}
	return leer(p, "/api/v1/search/files", q, func(x struct {
		Projects []struct {
			Org     string `json:"org"`
			Project string `json:"project"`
			Tx      uint64 `json:"tx"`
			Total   int    `json:"total"`
			Files   []struct {
				Path string `json:"path"`
			} `json:"files"`
		} `json:"projects"`
		Unsearched []struct {
			Org     string `json:"org"`
			Project string `json:"project"`
		} `json:"unsearched"`
		Next string `json:"next"`
	}) {
		for _, pr := range x.Projects {
			p.di("%s/%s (@%d)", linea(pr.Org), linea(pr.Project), pr.Tx)
			for _, f := range pr.Files {
				p.di("  %s", linea(f.Path))
			}
			if pr.Total > len(pr.Files) {
				p.di("  … %d más: acota con proyecto:%s/%s", pr.Total-len(pr.Files), linea(pr.Org), linea(pr.Project))
			}
		}
		if len(x.Projects) == 0 {
			p.di("Ningún archivo en lo que se miró.")
		}
		for _, s := range x.Unsearched {
			p.di("Sin mirar: %s/%s", linea(s.Org), linea(s.Project))
		}
		if x.Next != "" {
			p.di("Quedan proyectos; para seguir: --despues %s", linea(x.Next))
		}
	})
}
