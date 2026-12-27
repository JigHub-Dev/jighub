// Package reglaclaves es el único sitio que dice qué frena un proyecto por nombres de archivo y claves. La regla la junta
// jig (`[scan]` de jig.toml en la punta o, sin él, el defecto del proyecto) y la da `project_info` en `scan`: jighub no lee
// jig.toml. jighub solo frena lo que se sabe que el proyecto tiene escrito: la revisión viene apagada.
//
// Con `jig.toml` (el proyecto tiene `[scan]`) manda lo escrito: solo `block` frena aquí (de `warn` avisa jig), la retención
// no se aplica y con `keys = "block"` una clave escrita dentro de un archivo no se puede confirmar. Con `{error}` (no se pudo
// leer jig.toml) jighub frena entero: no entran los archivos de claves por su nombre, como en jig, lo que parece una clave
// pide confirmarse y vale la retención. En lo demás (sin `[scan]`, sin ese dato o si no se puede preguntar) nada frena ni
// pide confirmarse, salvo la retención que alguien haya encendido en ajustes. Las reglas escritas las aplica además jig al
// entrar, así que un fallo pasajero al preguntar no las pierde.
package reglaclaves

import (
	"context"
	"encoding/json"
	"path"
	"regexp"
	"slices"
	"strings"

	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/rutaglob"
	"jighub/internal/secretos"
	"jighub/internal/textos"
	"jighub/internal/udiff"
)

// Rule es la regla efectiva de un proyecto. El valor cero es la que frena entero; la de un proyecto la da For.
type Rule struct {
	quietEnv, quietKeys, quietContent, noHold, strict bool
	out                                               []string
	allow                                             []exception
	unread                                            []int    // las [[scan.allow]] (desde 1) cuyo value no se entiende
	confirmed                                         []string // las rutas que quien escribe confirmó
	old                                               func(path string) []byte
}

// exception es un `[[scan.allow]]`. Sin value exime la ruta entera; con él, solo lo hallado que case.
type exception struct {
	class, path string
	value       *regexp.Regexp
}

// Full es la lista entera de jig y todos sus frenos: para explicar lo que jig rechazó y para nombrar, antes de que haya
// proyecto, los archivos de claves.
func Full() Rule { return Rule{} }

// none es no frenar nada por el contenido ni por el nombre: la de un proyecto sin reglas escritas.
func none() Rule { return Rule{quietEnv: true, quietKeys: true, quietContent: true} }

type projects interface {
	ProjectInfo(ctx context.Context, project string) (jigd.Info, error)
}

// For es la regla efectiva del proyecto de jig. jd es el cliente de jigd; si no se puede preguntar, nada frena.
func For(ctx context.Context, jd any, project string) Rule {
	src, ok := jd.(projects)
	if c, isClient := jd.(*jigd.Client); !ok || isClient && c == nil { // un cliente nulo dentro de `any` no es nil
		return none()
	}
	info, err := src.ProjectInfo(ctx, project)
	if err != nil {
		return none()
	}
	return Parse(info.Scan)
}

// Parse lee el campo `scan` de `project_info`.
func Parse(raw json.RawMessage) Rule {
	var s struct {
		Error       string   `json:"error"`
		Source      string   `json:"source"`
		Env         string   `json:"env"`
		Keys        string   `json:"keys"`
		KeysContent string   `json:"keys_content"`
		Out         []string `json:"out"`
		Allow       []struct {
			Class string  `json:"class"`
			Path  string  `json:"path"`
			Value *string `json:"value"`
		} `json:"allow"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &s) != nil {
		return none()
	}
	if s.Error != "" {
		return Full()
	}
	if s.Source != "jig.toml" {
		return none()
	}
	// Una acción que no se conoce frena.
	quiet := func(action string) bool { return action == "off" || action == "warn" }
	r := Rule{quietEnv: quiet(s.Env), quietKeys: quiet(s.Keys), quietContent: quiet(s.KeysContent), noHold: true, out: s.Out}
	r.strict = !r.quietContent
	for i, a := range s.Allow {
		e := exception{class: a.Class, path: a.Path}
		if a.Value != nil {
			re, err := regexp.Compile(*a.Value)
			if err != nil { // la excepción no aplica, y se dice al rechazar
				r.unread = append(r.unread, i+1)
				continue
			}
			e.value = re
		}
		r.allow = append(r.allow, e)
	}
	return r
}

// Blocks dice si un archivo con esa ruta no entra: por su nombre de claves o por `[scan] out`.
func (r Rule) Blocks(p string) bool {
	return r.Listed(p) || udiff.BlockedName(p) && r.brakesName(p)
}

// Listed dice si la ruta está en `[scan] out`.
func (r Rule) Listed(p string) bool {
	return slices.ContainsFunc(r.out, func(pattern string) bool { return match(pattern, p) }) && !r.allowed("out", p)
}

// Written dice si la regla es la escrita en `[scan]` de jig.toml.
func (r Rule) Written() bool { return r.noHold }

// Why explica el rechazo de Blocks y qué hacer, en español: lo que lee la API. Para la web, WhyIn.
func (r Rule) Why(p string) string { return r.WhyIn(enEspanol, p) }

var enEspanol = idioma.Con(context.Background(), string(idioma.ES))

// WhyIn es Why en el idioma de ctx.
func (r Rule) WhyIn(ctx context.Context, p string) string {
	if r.Listed(p) {
		return textos.CuentasTokensReglaOut.T(ctx)
	}
	if r.noHold { // lo frena lo escrito en jig.toml, y ahí mismo se declara la excepción
		class := classOf(p)
		return textos.CuentasTokensReglaBlock.T(ctx, class, class, p)
	}
	if idioma.Actual(ctx) == idioma.ES {
		return udiff.BlockedWhy(p)
	}
	class, what := classOf(p), textos.CuentasTokensReglaClavesFuera
	if class == "env" {
		what = textos.CuentasTokensReglaClavesEnv
	}
	return textos.CuentasTokensReglaClaves.T(ctx) + what.T(ctx) + textos.CuentasTokensReglaVersionar.T(ctx, class, p)
}

// AsksName dice si el nombre del archivo es de los que suelen guardar secretos y por eso hay que confirmarlo.
// `.env.example` no lo es, como para jig: está para decir qué variables hacen falta.
func (r Rule) AsksName(p string) bool {
	base := path.Base(p)
	return !r.Confirmed(p) && udiff.FoldPath(base) != ".env.example" && secretos.NombreSensible(base) && r.brakesName(p)
}

// AsksContent dice si en ese archivo se busca lo que parece una clave antes de dejarlo entrar.
func (r Rule) AsksContent(p string) bool {
	return !r.quietContent && !r.allowed("keys", p) && (r.strict || !r.Confirmed(p))
}

// Confirm es la regla con las rutas que quien escribe confirmó: por su nombre ya no se preguntan, y lo de dentro tampoco
// salvo con `keys = "block"`.
func (r Rule) Confirm(paths ...string) Rule {
	r.confirmed = paths
	return r
}

// Confirmed dice si quien escribe confirmó esa ruta.
func (r Rule) Confirmed(p string) bool { return slices.Contains(r.confirmed, p) }

// Strict dice si lo hallado dentro de un archivo se rechaza sin poder confirmarlo.
func (r Rule) Strict() bool { return r.strict }

// Since es la regla sabiendo cómo estaban los archivos antes de lo que se escribe.
func (r Rule) Since(old func(path string) []byte) Rule {
	r.old = old
	return r
}

// Old es cómo estaba ese archivo, o nil si no estaba o no se sabe: las claves que ya traía no se preguntan ni se rechazan.
func (r Rule) Old(p string) []byte {
	if r.old == nil {
		return nil
	}
	return r.old(p)
}

// Except dice qué hallazgos de ese archivo exime un `[[scan.allow]]` con value; nil si ninguno.
func (r Rule) Except(p string) func(value string) bool {
	var exprs []*regexp.Regexp
	for _, a := range r.allow {
		if a.class == "keys" && a.value != nil && match(a.path, p) {
			exprs = append(exprs, a.value)
		}
	}
	if exprs == nil {
		return nil
	}
	return func(value string) bool {
		return slices.ContainsFunc(exprs, func(re *regexp.Regexp) bool { return re.MatchString(value) })
	}
}

// Note avisa de las excepciones que no se aplicaron, en español; vacío si no hay. Para la web, NoteIn.
func (r Rule) Note() string { return r.NoteIn(enEspanol) }

// NoteIn es Note en el idioma de ctx.
func (r Rule) NoteIn(ctx context.Context) string {
	var out strings.Builder
	for _, n := range r.unread {
		out.WriteString(textos.CuentasTokensExcepcionMal.T(ctx, n))
	}
	return out.String()
}

// Holds dice si vale la retención de claves que se enciende en ajustes.
func (r Rule) Holds() bool { return !r.noHold }

// brakesName dice si por su nombre la ruta se frena: `.env` va con `env` y lo demás con `keys`.
func (r Rule) brakesName(p string) bool {
	class, quiet := classOf(p), r.quietKeys
	if class == "env" {
		quiet = r.quietEnv
	}
	return !quiet && !r.allowed(class, p)
}

// classOf es la clase de `[scan]` de un archivo que se frena por su nombre.
func classOf(p string) string {
	if base := udiff.FoldPath(path.Base(p)); base == ".env" || strings.HasPrefix(base, ".env.") {
		return "env"
	}
	return "keys"
}

func (r Rule) allowed(class, p string) bool {
	return slices.ContainsFunc(r.allow, func(a exception) bool { return a.value == nil && a.class == class && match(a.path, p) })
}

func match(pattern, p string) bool {
	return rutaglob.Match(strings.Split(pattern, "/"), strings.Split(p, "/"))
}
