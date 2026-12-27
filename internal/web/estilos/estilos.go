// Package estilos elige, de una hoja de estilos minificada, las reglas que pueden aplicarse a un documento: las que no
// piden ninguna clase ni id que el documento no tenga. Salen en el orden de la hoja y dentro de sus @media y @container, así
// que mientras el documento no cambie se ve igual que con la hoja entera. Ante la duda (paréntesis, corchetes, escapes,
// @font-face, @keyframes) la regla entra.
package estilos

import (
	"bytes"
	"strings"
)

// Hoja es una hoja ya leída; se puede usar a la vez desde varias peticiones.
type Hoja struct{ nodos []nodo }

type nodo struct {
	texto    string // la regla entera o, si envuelve, su cabecera («@media print»)
	envuelve bool
	hijos    []nodo
	pide     [][]string // por cada selector de la lista, lo que exige (".x", "#y"); vacío: entra siempre
}

// Leer parte la hoja en reglas.
func Leer(css string) Hoja {
	nodos, _ := leer(css, 0)
	return Hoja{nodos}
}

func leer(css string, i int) (out []nodo, fin int) {
	ini := i
	for ; i < len(css); i++ {
		switch css[i] {
		case '"', '\'', '\\', '/':
			i = salta(css, i)
		case ';':
			if strings.HasPrefix(strings.TrimSpace(css[ini:i]), "@") {
				out = append(out, nodo{texto: css[ini : i+1]})
				ini = i + 1
			}
		case '}':
			return out, i
		case '{':
			cabecera := css[ini:i]
			if envuelve(cabecera) {
				n := nodo{texto: cabecera, envuelve: true}
				n.hijos, i = leer(css, i+1)
				out = append(out, n)
			} else {
				j := cierra(css, i)
				out = append(out, nodo{texto: css[ini:min(j+1, len(css))], pide: pide(cabecera)})
				i = j
			}
			ini = i + 1
		}
	}
	return out, i
}

// salta devuelve el último byte de lo que empieza en i (una cadena, un escape o un comentario), o i si no empieza nada.
func salta(css string, i int) int {
	switch c := css[i]; c {
	case '\\':
		return i + 1
	case '/':
		if i+1 < len(css) && css[i+1] == '*' {
			if j := strings.Index(css[i+2:], "*/"); j >= 0 {
				return i + 2 + j + 1
			}
			return len(css) - 1
		}
	case '"', '\'':
		for j := i + 1; j < len(css); j++ {
			if css[j] == '\\' {
				j++
			} else if css[j] == c {
				return j
			}
		}
		return len(css) - 1
	}
	return i
}

// cierra devuelve dónde se cierra el bloque que se abre en i.
func cierra(css string, i int) int {
	abiertos := 0
	for ; i < len(css); i++ {
		switch css[i] {
		case '"', '\'', '\\', '/':
			i = salta(css, i)
		case '{':
			abiertos++
		case '}':
			if abiertos--; abiertos == 0 {
				return i
			}
		}
	}
	return len(css) - 1
}

func envuelve(cabecera string) bool {
	c := strings.TrimSpace(cabecera)
	for _, p := range []string{"@media", "@supports", "@container", "@layer", "@scope", "@starting-style"} {
		if strings.HasPrefix(c, p) {
			return true
		}
	}
	return false
}

// pide saca de una lista de selectores las clases e ids que cada uno exige: las de fuera de :not(), :is(), :has() y [..].
func pide(lista string) [][]string {
	if strings.HasPrefix(strings.TrimSpace(lista), "@") {
		return nil
	}
	var todos [][]string
	var uno []string
	hondo := 0
	for i := 0; i < len(lista); i++ {
		switch c := lista[i]; {
		case c == '"' || c == '\'' || c == '\\' || c == '/':
			i = salta(lista, i)
		case c == '(' || c == '[':
			hondo++
		case c == ')' || c == ']':
			hondo--
		case hondo == 0 && c == ',':
			if len(uno) == 0 {
				return nil
			}
			todos, uno = append(todos, uno), nil
		case hondo == 0 && (c == '.' || c == '#'):
			j := i + 1
			for j < len(lista) && deNombre(lista[j]) {
				j++
			}
			if j > i+1 && (j == len(lista) || lista[j] != '\\') {
				uno = append(uno, lista[i:j])
			}
			i = j - 1
		}
	}
	if len(uno) == 0 {
		return nil
	}
	return append(todos, uno)
}

func deNombre(c byte) bool {
	return c == '-' || c == '_' || c >= 0x80 || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// Para devuelve las reglas que pueden aplicarse a html.
func (h Hoja) Para(html []byte) []byte {
	var b bytes.Buffer
	escribe(&b, h.nodos, presentes(html))
	return b.Bytes()
}

func escribe(b *bytes.Buffer, nodos []nodo, hay map[string]bool) {
	for _, n := range nodos {
		if n.envuelve {
			antes := b.Len()
			b.WriteString(n.texto)
			b.WriteByte('{')
			dentro := b.Len()
			escribe(b, n.hijos, hay)
			if b.Len() == dentro {
				b.Truncate(antes)
			} else {
				b.WriteByte('}')
			}
		} else if sirve(n.pide, hay) {
			b.WriteString(n.texto)
		}
	}
}

func sirve(pide [][]string, hay map[string]bool) bool {
	if len(pide) == 0 {
		return true
	}
selector:
	for _, s := range pide {
		for _, x := range s {
			if !hay[x] {
				continue selector
			}
		}
		return true
	}
	return false
}

// deGuiones son las clases que un guion pone al cargar sobre lo que ya pintó el servidor (el «#» de los títulos, el plegado
// del código…). Sus reglas van siempre: si la hoja entera tarda o no llega, eso no sale sin estilo.
var deGuiones = []string{".md-ancla", ".pliegue", ".sel-titulo", ".sel-lista", ".sel-actual", ".tab-cols"}

// presentes junta las clases (".x") y los ids ("#y") del documento, con las que le pondrán los guiones.
func presentes(html []byte) map[string]bool {
	hay := map[string]bool{}
	for _, c := range deGuiones {
		hay[c] = true
	}
	var clave []byte
	for _, a := range []struct {
		abre  []byte
		marca byte
	}{{[]byte(` class="`), '.'}, {[]byte(` id="`), '#'}} {
		for resto := html; ; {
			i := bytes.Index(resto, a.abre)
			if i < 0 {
				break
			}
			resto = resto[i+len(a.abre):]
			j := bytes.IndexByte(resto, '"')
			if j < 0 {
				break
			}
			for _, nombre := range bytes.Fields(resto[:j]) {
				clave = append(append(clave[:0], a.marca), nombre...)
				if !hay[string(clave)] {
					hay[string(clave)] = true
				}
			}
			resto = resto[j:]
		}
	}
	return hay
}
