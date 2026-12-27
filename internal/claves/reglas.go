// Package claves detecta claves y contraseñas en lo que entra y en la historia de un proyecto (docs/diseno/CLAVES-FILTRADAS.md).
// Qué se reconoce como una clave lo define internal/secretos.
//
// El valor de una clave no sale de este paquete: Match lo guarda sin exportar y solo deja ver dónde está, una pista con el
// prefijo público y una huella con clave. Nada de aquí escribe contenido de un archivo en logs ni en errores.
package claves

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/idioma"
	"jighub/internal/secretos"
	"jighub/internal/textos"
)

const (
	// MaxFile es el archivo más grande que se mira; los mayores se saltan y se cuentan.
	MaxFile = 1 << 20
	// maxValues son los valores distintos que se sacan de un archivo y maxRaw las coincidencias que se miran por regla. Son
	// topes altos a propósito: lo que ya estaba o está marcado se quita después, y si se llenan, quien retiene niega el cambio.
	maxValues = 2000
	maxRaw    = 10000
)

// Label es el nombre del tipo de hallazgo en español, lo que lee la API. Para la web, LabelTexto.
func Label(id string) string { return LabelTexto(id).En(idioma.ES) }

// LabelTexto es el nombre del tipo de hallazgo que ve la persona.
func LabelTexto(id string) idioma.Texto {
	if f := secretos.Por(id); f != nil {
		return f.Nombre
	}
	return textos.CuentasTokensClave
}

// Advice es qué hacer con un hallazgo de ese tipo, en español. Para la web, AdviceTexto.
func Advice(id string) string { return AdviceTexto(id).En(idioma.ES) }

// AdviceTexto es qué hacer con un hallazgo de ese tipo.
func AdviceTexto(id string) idioma.Texto {
	if f := secretos.Por(id); f != nil {
		return f.Consejo
	}
	return secretos.RevocaEnProveedor
}

// Match es una clave encontrada en un archivo.
type Match struct {
	Rule   string
	Line   int
	value  string
	prefix string
}

// Format evita que el valor acabe en un log o en un error: cualquier verbo enseña solo dónde está.
func (m Match) Format(f fmt.State, _ rune) { fmt.Fprintf(f, "%s:%d", m.Rule, m.Line) }

// Hint es lo único del valor que se enseña: el prefijo público y los cuatro últimos caracteres. Vacío si no hay prefijo
// (contraseñas, direcciones y claves privadas).
func (m Match) Hint() string {
	switch {
	case m.prefix == "":
		return ""
	case len(m.value) < len(m.prefix)+16:
		return m.prefix + "…"
	}
	return m.prefix + "…" + m.value[len(m.value)-4:]
}

// Fingerprint identifica el valor dentro de un proyecto sin guardarlo: sin la clave de la instalación no se puede probar
// contraseñas contra ella.
func (m Match) Fingerprint(key []byte, project uuid.UUID) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(project[:])
	mac.Write([]byte(m.value))
	return mac.Sum(nil)
}

// Key deriva de la clave maestra de la instalación la de las huellas.
func Key(master []byte) []byte {
	mac := hmac.New(sha256.New, master)
	mac.Write([]byte("jighub:claves-huella:v1"))
	return mac.Sum(nil)
}

// Binary dice si el contenido no es texto.
func Binary(data []byte) bool { return bytes.IndexByte(data, 0) >= 0 }

// SkipPath dice si el archivo no se mira: código de terceros, archivos de dependencias y generados comprimidos.
func SkipPath(p string) bool {
	for _, part := range strings.Split(path.Dir(p), "/") {
		switch part {
		case "node_modules", "vendor", "third_party", "bower_components":
			return true
		}
	}
	switch path.Base(p) {
	case "package-lock.json", "npm-shrinkwrap.json", "yarn.lock", "pnpm-lock.yaml", "go.sum", "Cargo.lock", "composer.lock",
		"Gemfile.lock", "poetry.lock", "uv.lock":
		return true
	}
	return strings.HasSuffix(p, ".min.js") || strings.HasSuffix(p, ".min.css") || strings.HasSuffix(p, ".map")
}

// Scan busca claves en el contenido de un archivo, en el orden en que aparecen y sin repetir valores.
func Scan(p string, data []byte) []Match {
	out, _ := scan(p, data)
	return out
}

// scan es Scan diciendo además si se llenó un tope: full quiere decir que puede haber claves sin mirar.
func scan(p string, data []byte) (out []Match, full bool) {
	if len(data) == 0 || len(data) > MaxFile || Binary(data) {
		return nil, false
	}
	text := string(data)
	lower := ""
	type found struct {
		at int
		m  Match
	}
	var all []found
	seen := map[string]bool{}
	for _, f := range secretos.Formatos {
		if !f.Aplica(p) {
			continue
		}
		if f.Buscar(p, text, maxRaw, &lower, func(at, end int) bool {
			v := text[at:end]
			if f.ID == "private-key" {
				v = secretos.Juntar(v)
			}
			// Un valor que ya contó otro formato (o que lo contiene) no se repite con la contraseña genérica.
			if seen[v] || f.ID == "password" && containsAny(v, seen) {
				return true
			}
			if len(all) == maxValues {
				full = true
				return false
			}
			// Una copia: un trozo del texto retendría el archivo entero mientras viva el hallazgo.
			v = strings.Clone(v)
			seen[v] = true
			m := Match{Rule: f.ID, value: v}
			for _, pre := range f.Prefijos {
				if strings.HasPrefix(v, pre) {
					m.prefix = pre
					break
				}
			}
			all = append(all, found{at, m})
			return true
		}) {
			full = true
		}
	}
	slices.SortStableFunc(all, func(a, b found) int { return a.at - b.at })
	out = make([]Match, len(all))
	line, done := 1, 0
	for i, f := range all {
		line += strings.Count(text[done:f.at], "\n")
		done = f.at
		out[i] = f.m
		out[i].Line = line
	}
	return out, full
}

func containsAny(v string, seen map[string]bool) bool {
	for s := range seen {
		if strings.Contains(v, s) {
			return true
		}
	}
	return false
}
