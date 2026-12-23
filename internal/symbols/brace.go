package symbols

import (
	"regexp"
	"strings"
	"sync"
)

// Motor de los lenguajes con llaves (JavaScript, TypeScript, Rust, C, C++, Java, Kotlin, Swift, PHP, shell y templ).
//
// Cada lenguaje es una lista de reglas (expresiones regulares ancladas al principio de la línea, sobre el texto con comentarios
// y cadenas enmascarados). El motor lleva la cuenta de las llaves para saber dónde está:
//   - una declaración solo vale «a nivel de declaración»: fuera de cualquier cuerpo de función, a nivel del archivo, de un
//     módulo o directamente dentro de una clase;
//   - una regla con `open` abre un ámbito cuando aparece su `{` (en la misma línea o hasta tres líneas después) y lo cierra con
//     la llave que la empareja; un `;` antes de la llave cancela (declaración adelantada, `struct A;`).

type ctxBits int

const (
	cTop    ctxBits = 1 // a nivel del archivo o dentro de un módulo/espacio de nombres
	cMember ctxBits = 2 // directamente dentro de una clase, struct, trait, interfaz…
	cBoth           = cTop | cMember
)

type scopeKind int

const (
	scopeNone scopeKind = iota
	scopeContainer
	scopeNamespace
)

type rule struct {
	re     *regexp.Regexp
	kind   string    // tipo del símbolo; "" si la regla solo abre un ámbito
	member string    // tipo cuando está dentro de un contenedor (una función pasa a ser método)
	ctx    ctxBits   // dónde vale
	name   int       // grupo del nombre
	scopeG int       // grupo con el ámbito explícito (receptor)
	kindG  int       // grupo cuyo texto decide el tipo, según kindMap
	open   scopeKind // abre un ámbito
	anon   bool      // ámbito sin nombre: el nombre llega en `} nombre;`
	accept func(a accept) bool
}

// accept es lo que ve la función de aceptación de una regla.
type accept struct {
	name      string // nombre completo (con calificación `A::b`)
	base      string // nombre sin calificación
	prefix    string // lo que hay antes del nombre en la línea
	line      string // la línea enmascarada
	member    bool   // dentro de un contenedor
	inFuncCol bool   // empieza en la columna 0
}

type langDef struct {
	mask      maskCfg
	rules     []rule
	kindMap   map[string]string
	skipNames map[string]bool
	noBraces  bool // sin ámbitos: todo cuenta como nivel de declaración (templ)
	cpp       bool // continuación de macros con `\` y líneas `#…` fuera del recuento de llaves
}

type scope struct {
	name  string
	kind  scopeKind
	depth int
	anon  bool
}

// extractBrace recorre el texto línea a línea con las reglas del lenguaje.
func extractBrace(text string, l langDef) []Symbol {
	masked := text
	if l.mask.quotes != "" || len(l.mask.line) > 0 || len(l.mask.block) > 0 || l.mask.multi != "" {
		masked = mask(text, l.mask)
	}
	orig := strings.Split(text, "\n")
	ml := strings.Split(masked, "\n")
	var out []Symbol
	var stack []scope
	depth := 0
	var pending *scope
	pendingAge := 0
	cont := false // la línea anterior terminó en `\` (macro de C)
	for i, m := range ml {
		o := orig[i]
		sig := sync.OnceValue(func() string { return shortSig(o) }) // una línea puede dar muchos símbolos
		skipLine := false
		if l.cpp {
			trim := strings.TrimSpace(m)
			if cont {
				skipLine = true
			} else if strings.HasPrefix(trim, "#") && !strings.HasPrefix(trim, "#define") {
				skipLine = true
			}
			cont = strings.HasSuffix(strings.TrimRight(o, " \t"), "\\")
		}
		if skipLine {
			continue
		}
		curDepth := 0
		inContainer := false
		if len(stack) > 0 {
			curDepth = stack[len(stack)-1].depth
			inContainer = stack[len(stack)-1].kind == scopeContainer
		}
		atDecl := l.noBraces || depth == curDepth
		if atDecl && strings.TrimSpace(m) != "" {
			head := m[:min(len(m), maxDeclLine)] // las reglas van ancladas al principio: una línea enorme no se recorre entera
			for _, r := range l.rules {
				if inContainer && r.ctx&cMember == 0 || !inContainer && r.ctx&cTop == 0 {
					continue
				}
				sub := r.re.FindStringSubmatchIndex(head)
				if sub == nil {
					continue
				}
				g := func(n int) string {
					if n <= 0 || 2*n+1 >= len(sub) || sub[2*n] < 0 {
						return ""
					}
					return m[sub[2*n]:sub[2*n+1]]
				}
				name := g(r.name)
				base := name
				scopeName := g(r.scopeG)
				if k := strings.LastIndex(name, "::"); k >= 0 {
					base, scopeName = name[k+2:], name[:k]
				}
				if r.kind != "" && (name == "" || l.skipNames[base]) {
					continue
				}
				if r.accept != nil {
					prefix := ""
					if sub[2*r.name] >= 0 {
						prefix = strings.TrimSpace(m[:sub[2*r.name]])
					}
					if !r.accept(accept{name: name, base: base, prefix: prefix, line: m, member: inContainer, inFuncCol: len(m) > 0 && m[0] != ' ' && m[0] != '\t'}) {
						continue
					}
				}
				kind := r.kind
				if kind != "" && r.kindG > 0 {
					if k, ok := l.kindMap[g(r.kindG)]; ok {
						kind = k
					} else if g(r.kindG) != "" {
						kind = l.kindMap[strings.Join(strings.Fields(g(r.kindG)), " ")]
					}
				}
				if inContainer && r.member != "" {
					kind = r.member
				}
				if kind != "" {
					if scopeName == "" {
						scopeName = scopeNames(stack)
					}
					nameCol := sub[2*r.name]
					if scopeName != "" && strings.Contains(name, "::") {
						nameCol = sub[2*r.name] + strings.LastIndex(name, "::") + 2
					}
					out = append(out, Symbol{Name: base, Kind: kind, Line: i + 1, Col: runeCol(o, nameCol), Scope: scopeName, Sig: sig()})
				}
				if r.open != scopeNone {
					pending = &scope{name: base, kind: r.open, anon: r.anon}
					if r.kind == "" && name != "" {
						pending.name = name
					}
					pendingAge = 0
				} else {
					pending = nil
				}
				break
			}
		}
		if l.noBraces {
			continue
		}
		// recuento de llaves
		for k := 0; k < len(m); k++ {
			switch m[k] {
			case '{':
				depth++
				if pending != nil {
					pending.depth = depth
					stack = append(stack, *pending)
					pending = nil
				}
			case '}':
				if n := len(stack); n > 0 && stack[n-1].depth == depth {
					top := stack[n-1]
					stack = stack[:n-1]
					if top.anon {
						if mm := reAnonName.FindStringSubmatchIndex(m[k:]); mm != nil {
							out = append(out, Symbol{Name: m[k+mm[2] : k+mm[3]], Kind: KindType, Line: i + 1, Col: runeCol(o, k+mm[2]), Sig: sig()})
						}
					}
				}
				if depth > 0 {
					depth--
				}
			case ';':
				if pending != nil {
					pending = nil
				}
			}
		}
		if pending != nil {
			pendingAge++
			if pendingAge > 3 {
				pending = nil
			}
		}
	}
	return out
}

var reAnonName = regexp.MustCompile(`^\}\s*\*?\s*([A-Za-z_]\w*)\s*[,;\[]`)

// scopeNames junta los nombres de los ámbitos abiertos («A.B»).
func scopeNames(stack []scope) string {
	var parts []string
	// Solo los de más adentro: con miles de ámbitos anidados, repetir la cadena entera en cada símbolo pedía gigabytes.
	for i := max(len(stack)-maxScopeNames, 0); i < len(stack); i++ {
		if stack[i].name != "" {
			parts = append(parts, clipName(stack[i].name))
		}
	}
	return strings.Join(parts, ".")
}

// Topes de la cadena de ámbito de un símbolo.
const (
	maxScopeNames = 8
	maxScopeName  = 80   // bytes de cada nombre
	maxDeclLine   = 2000 // bytes de una línea en los que se busca una declaración
)

func clipName(s string) string {
	if len(s) <= maxScopeName {
		return s
	}
	return strings.ToValidUTF8(s[:maxScopeName], "")
}

func rx(s string) *regexp.Regexp { return regexp.MustCompile(s) }

// isMacroName dice si un nombre parece de macro o de constante (MAYÚSCULAS_Y_GUIONES_BAJOS, al menos dos caracteres).
func isMacroName(s string) bool {
	if len(s) < 2 {
		return false
	}
	up := false
	for _, c := range s {
		switch {
		case c >= 'A' && c <= 'Z':
			up = true
		case c == '_' || (c >= '0' && c <= '9'):
		default:
			return false
		}
	}
	return up
}

func set(words ...string) map[string]bool {
	m := make(map[string]bool, len(words))
	for _, w := range words {
		m[w] = true
	}
	return m
}
