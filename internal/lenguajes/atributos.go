package lenguajes

// Lo que un proyecto corrige del reparto en el .gitattributes de su raíz, con los atributos de linguist que ya usan GitHub y
// GitLab: linguist-vendored, linguist-generated y linguist-documentation (no cuentan), linguist-language=Nombre y
// linguist-detectable. Lo que ya queda fuera por omisión (vendor, node_modules, dist, binarios, lockfiles) no se vuelve a contar.

import (
	"context"
	"path"
	"strings"

	"jighub/internal/ajeno"
	"jighub/internal/highlight"
	"jighub/internal/rutaglob"
)

// ArchivoAtributos es el único .gitattributes que se lee: el de la raíz.
const ArchivoAtributos = ".gitattributes"

const (
	// MaxAtributos son los bytes que se leen del archivo.
	MaxAtributos = 64 << 10
	maxReglas    = 500
	maxPatron    = 300
	// entre todos los patrones: cada archivo del árbol se compara con cada uno, y lo que cuesta crece con su largo
	maxPatrones     = 16 << 10
	maxAvisos       = 20
	prefijoLinguist = "linguist-"
)

// AvisoAtributos es una línea que no hará lo que se espera.
type AvisoAtributos struct {
	Linea   int
	Mensaje string
}

// Atributos es un .gitattributes ya leído. El valor cero no cambia nada.
type Atributos struct {
	reglas []reglaAtributos
	Avisos []AvisoAtributos
}

type reglaAtributos struct {
	tramos []string
	// porNombre: el patrón no lleva «/» y vale para el nombre del archivo en cualquier carpeta.
	porNombre bool
	// nil: la regla no lo toca.
	fuera      map[string]bool // vendored, generated, documentation
	detectable *bool
	lenguaje   *string
}

// LeerAtributos lee las reglas de linguist; las demás líneas son de git y no se miran.
func LeerAtributos(data []byte) Atributos {
	a, err := ajeno.Analizar(context.Background(), "gitattributes", len(data), ajeno.Tope, ajeno.Plazo, func() (Atributos, error) { return leerAtributosHere(data), nil })
	if err != nil {
		return Atributos{Avisos: []AvisoAtributos{{0, "no se pudo analizar"}}} // idioma: no: avisos que no se enseñan en ningún sitio
	}
	return a
}

func leerAtributosHere(data []byte) Atributos {
	var a Atributos
	avisar := func(linea int, mensaje string) {
		if len(a.Avisos) < maxAvisos {
			a.Avisos = append(a.Avisos, AvisoAtributos{linea, mensaje})
		}
	}
	if len(data) > MaxAtributos {
		data = data[:MaxAtributos]
		avisar(0, "pasa de 64 KiB: solo se lee el principio") // idioma: no: avisos que no se enseñan en ningún sitio
	}
	bytesPatrones := 0
	for i, l := range strings.Split(string(data), "\n") {
		n, campos := i+1, strings.Fields(l)
		if len(campos) < 2 || strings.HasPrefix(campos[0], "#") || strings.HasPrefix(campos[0], "[") || !strings.Contains(l, prefijoLinguist) {
			continue
		}
		patron := campos[0]
		switch {
		case strings.HasPrefix(patron, `"`):
			avisar(n, "jighub no lee patrones entre comillas: usa ? en lugar del espacio") // idioma: no: avisos que no se enseñan en ningún sitio
			continue
		case strings.HasPrefix(patron, "!"):
			avisar(n, "un patrón de .gitattributes no puede empezar por !: escribe el atributo con -, como -linguist-detectable") // idioma: no: avisos que no se enseñan en ningún sitio
			continue
		case strings.HasSuffix(patron, "/"):
			avisar(n, "un patrón acabado en / no alcanza ningún archivo: escribe "+recorta(patron)+"**") // idioma: no: avisos que no se enseñan en ningún sitio
			continue
		case len(patron) > maxPatron:
			avisar(n, "el patrón es demasiado largo") // idioma: no: avisos que no se enseñan en ningún sitio
			continue
		case len(a.reglas) == maxReglas:
			avisar(n, "hay más de 500 reglas: las demás no se leen") // idioma: no: avisos que no se enseñan en ningún sitio
			return a
		}
		if bytesPatrones += len(patron); bytesPatrones > maxPatrones {
			avisar(n, "los patrones pasan de 16 KiB entre todos: desde esta línea no se leen") // idioma: no: avisos que no se enseñan en ningún sitio
			return a
		}
		r := reglaAtributos{porNombre: !strings.Contains(patron, "/"), tramos: strings.Split(strings.TrimPrefix(patron, "/"), "/")}
		for _, attr := range campos[1:] {
			if strings.HasPrefix(attr, "#") {
				break
			}
			nombre, valor, conValor := strings.Cut(attr, "=")
			puesto := true
			switch {
			case strings.HasPrefix(nombre, "-"), strings.HasPrefix(nombre, "!"):
				nombre, puesto = nombre[1:], false
			case conValor && valor == "false":
				puesto = false
			}
			clase, esLinguist := strings.CutPrefix(nombre, prefijoLinguist)
			if !esLinguist {
				continue
			}
			switch clase {
			case "vendored", "generated", "documentation":
				if r.fuera == nil {
					r.fuera = map[string]bool{}
				}
				r.fuera[clase] = puesto
			case "detectable":
				r.detectable = &puesto
			case "language":
				lang := ""
				if puesto {
					if lang = highlight.NombreDeLenguaje(valor); lang == "" {
						avisar(n, "jighub no conoce el lenguaje «"+recorta(valor)+"»: usa su nombre habitual (go, python, typescript…)") // idioma: no: avisos que no se enseñan en ningún sitio
						continue
					}
				}
				r.lenguaje = &lang
			default:
				avisar(n, "«"+recorta(nombre)+"» no es un atributo que jighub lea: vendored, generated, documentation, detectable o language") // idioma: no: avisos que no se enseñan en ningún sitio
			}
		}
		a.reglas = append(a.reglas, r)
	}
	return a
}

func recorta(s string) string {
	if r := []rune(s); len(r) > 60 {
		return string(r[:60]) + "…"
	}
	return s
}

// Clasificar es Clasificar con las correcciones del proyecto. ruta es la del proyecto, con la que casan los patrones; relativa,
// la que se mira para lo que queda fuera por omisión (la de dentro de la carpeta que se cuenta).
func (a Atributos) Clasificar(ruta, relativa string, tam int64) (string, bool) {
	lang, cuenta := Clasificar(relativa, tam)
	if len(a.reglas) == 0 || tam <= 0 {
		return lang, cuenta
	}
	partes, nombre := strings.Split(ruta, "/"), path.Base(ruta)
	fuera := map[string]bool{}
	var detectable *bool
	var puesto *string
	for _, r := range a.reglas { // la última que alcanza gana, atributo por atributo
		if r.porNombre && !rutaglob.Name(r.tramos[0], nombre) || !r.porNombre && !rutaglob.Match(r.tramos, partes) {
			continue
		}
		for k, v := range r.fuera {
			fuera[k] = v
		}
		if r.detectable != nil {
			detectable = r.detectable
		}
		if r.lenguaje != nil {
			puesto = r.lenguaje
		}
	}
	if fuera["vendored"] || fuera["generated"] || fuera["documentation"] || detectable != nil && !*detectable {
		return "", false
	}
	bajo := strings.ToLower(nombre)
	if EnCarpetaExcluida(relativa) || extensionesBinarias[path.Ext(bajo)] || lockfiles[bajo] {
		return lang, cuenta
	}
	quiere := detectable != nil && *detectable
	switch {
	case puesto != nil && *puesto != "" && (quiere || !sinCodigo[strings.ToLower(*puesto)]):
		return *puesto, true
	case quiere && !cuenta:
		if l := highlight.Lenguaje(nombre); l != "" {
			return l, true
		}
	}
	return lang, cuenta
}
