// Package claves detecta claves y contraseñas en lo que entra y en la historia de un proyecto (docs/diseno/CLAVES-FILTRADAS.md).
//
// El valor de una clave no sale de este paquete: Match lo guarda sin exportar y solo deja ver dónde está, una pista con el
// prefijo público y una huella con clave. Nada de aquí escribe contenido de un archivo en logs ni en errores.
package claves

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"fmt"
	"math"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/google/uuid"
)

const (
	// MaxFile es el archivo más grande que se mira; los mayores se saltan y se cuentan.
	MaxFile = 1 << 20
	// maxValues son los valores distintos que se sacan de un archivo y maxRaw las coincidencias que se miran por regla. Son
	// topes altos a propósito: lo que ya estaba o está marcado se quita después, y si se llenan, quien retiene niega el cambio.
	maxValues = 2000
	maxRaw    = 10000
)

type rule struct {
	id, label, advice string
	// anchors son textos sin los que la expresión no puede coincidir: se comprueban antes. Con fold, sin distinguir mayúsculas.
	anchors []string
	fold    bool
	re      *regexp.Regexp
	group   int // el grupo de re que es el valor
	// prefixes son los prefijos públicos del formato: solo entonces la pista enseña algo del valor.
	prefixes []string
	only     func(p string) bool
	valid    func(value, p string, sub []string) bool
}

const revoke = "Revócala en el proveedor, crea otra y guárdala fuera del código."

var rules = []rule{
	{id: "aws", label: "Clave de acceso de AWS", advice: "Desactívala en IAM de AWS, crea otra y guárdala fuera del código.",
		anchors: []string{"AKIA", "ASIA"}, re: regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`), prefixes: []string{"AKIA", "ASIA"}, valid: notPlaceholder},
	{id: "github", label: "Token de GitHub", advice: revoke, anchors: []string{"ghp_", "gho_", "ghu_", "ghs_", "ghr_", "github_pat_"},
		re:       regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{36,255}|github_pat_[A-Za-z0-9_]{60,255})\b`),
		prefixes: []string{"ghp_", "gho_", "ghu_", "ghs_", "ghr_", "github_pat_"}, valid: notPlaceholder},
	{id: "gitlab", label: "Token de GitLab", advice: revoke, anchors: []string{"glpat-"},
		re: regexp.MustCompile(`\bglpat-[0-9A-Za-z_\-]{20,255}`), prefixes: []string{"glpat-"}, valid: notPlaceholder},
	{id: "stripe", label: "Clave secreta de Stripe en vivo", advice: "Genera otra en el panel de Stripe y revisa los movimientos.",
		anchors: []string{"_live_"}, re: regexp.MustCompile(`\b(?:sk|rk)_live_[0-9A-Za-z]{20,255}\b`), prefixes: []string{"sk_live_", "rk_live_"}, valid: notPlaceholder},
	{id: "slack", label: "Token de Slack", advice: revoke, anchors: []string{"xox"},
		re: regexp.MustCompile(`\bxox[baprs]-[0-9A-Za-z\-]{20,255}`), prefixes: []string{"xoxb-", "xoxa-", "xoxp-", "xoxr-", "xoxs-"}, valid: notPlaceholder},
	{id: "slack-webhook", label: "Webhook de Slack", advice: "Borra ese webhook en Slack y crea otro.", anchors: []string{"hooks.slack.com/services/"},
		re: regexp.MustCompile(`https://hooks\.slack\.com/services/T[A-Z0-9]{6,20}/B[A-Z0-9]{6,20}/[A-Za-z0-9]{20,64}`), valid: notPlaceholder},
	{id: "google", label: "Clave de API de Google", advice: "Restríngela o bórrala en la consola de Google Cloud y crea otra.",
		anchors: []string{"AIza"}, re: regexp.MustCompile(`\bAIza[0-9A-Za-z_\-]{35}`), prefixes: []string{"AIza"}, valid: notPlaceholder},
	{id: "anthropic", label: "Clave de API de Anthropic", advice: revoke, anchors: []string{"sk-ant-"},
		re: regexp.MustCompile(`\bsk-ant-[A-Za-z0-9_\-]{32,255}`), prefixes: []string{"sk-ant-"}, valid: notPlaceholder},
	{id: "openai", label: "Clave de API de OpenAI", advice: revoke, anchors: []string{"sk-proj-", "sk-svcacct-", "sk-admin-"},
		re: regexp.MustCompile(`\bsk-(?:proj|svcacct|admin)-[A-Za-z0-9_\-]{40,255}`), prefixes: []string{"sk-proj-", "sk-svcacct-", "sk-admin-"}, valid: notPlaceholder},
	{id: "npm", label: "Token de npm", advice: revoke, anchors: []string{"npm_"}, re: regexp.MustCompile(`\bnpm_[A-Za-z0-9]{36}\b`),
		prefixes: []string{"npm_"}, valid: notPlaceholder},
	{id: "jighub", label: "Token de jighub", advice: "Revócalo en jighub (Ajustes → Tokens, o donde se creó) y crea otro.", anchors: []string{"jh_"},
		re:       regexp.MustCompile(`\bjh_(?:pat|agt|oat|ort|oac|ocs|scim|inv|dvc)_[0-9A-Za-z]{30,255}\b`),
		prefixes: []string{"jh_pat_", "jh_agt_", "jh_oat_", "jh_ort_", "jh_oac_", "jh_ocs_", "jh_scim_", "jh_inv_", "jh_dvc_"}, valid: notPlaceholder},
	{id: "private-key", label: "Clave privada", advice: "Genera un par de claves nuevo y quita la pública antigua de donde se aceptaba.",
		anchors: []string{"PRIVATE KEY"}, group: 1, valid: func(v, _ string, _ []string) bool { return len(squash(v)) >= 48 },
		re: regexp.MustCompile(`-----BEGIN (?:[A-Z0-9]+ )*PRIVATE KEY(?: BLOCK)?-----(?:\r?\n|\\r|\\n)+(?:[A-Za-z][A-Za-z\-]*: [^\r\n\\]*(?:\r?\n|\\r|\\n)+)*` +
			`((?:[A-Za-z0-9+/=]+(?:\r?\n|\\r|\\n|[ \t])+)*[A-Za-z0-9+/=]+)`)},
	{id: "db-url", label: "Contraseña en una dirección de base de datos", advice: "Cambia la contraseña en la base de datos y pon la dirección en una variable de entorno.",
		anchors: []string{"://"}, group: 1, valid: validURL,
		re: regexp.MustCompile("\\b(?:postgres(?:ql)?|mysql|mariadb|mongodb(?:\\+srv)?|rediss?|amqps?)://[^\\s:/@'\"`<>]*:([^\\s@'\"`<>/]{6,256})@([A-Za-z0-9.\\-]{1,253}|\\[[0-9a-fA-F:]{2,45}\\])")},
	{id: "password", label: passwordLabel, advice: passwordAdvice, fold: true, anchors: secretWords, group: 1, valid: validPassword,
		re: regexp.MustCompile(`(?i)[A-Za-z0-9_.\-]{0,40}(?:password|passwd|pwd|secret|api[_\-]?key|access[_\-]?key|private[_\-]?key|auth[_\-]?token|contraseña|contrasena)` +
			`[A-Za-z0-9_.\-]{0,20}["']?[ \t]{0,8}(?::=|=>|=|:)[ \t]{0,8}["']([^"' \t\r\n]{12,200})["']`)},
	// En un .env el valor no lleva comillas.
	{id: "password", label: passwordLabel, advice: passwordAdvice, anchors: []string{"PASSWORD", "PASSWD", "SECRET", "TOKEN", "API_KEY", "PRIVATE_KEY"},
		group: 1, valid: validPassword, only: envFile,
		re: regexp.MustCompile(`(?m)^[ \t]{0,8}(?:export[ \t]+)?[A-Z0-9_]{0,40}(?:PASSWORD|PASSWD|SECRET|TOKEN|API_KEY|PRIVATE_KEY)[A-Z0-9_]{0,20}=([^ \t\r\n#'"][^ \t\r\n'"]{11,199})[ \t]*\r?$`)},
}

const (
	passwordLabel  = "Contraseña o secreto escrito en el código"
	passwordAdvice = "Cámbialo donde se use y léelo de una variable de entorno o de un gestor de secretos."
)

var secretWords = []string{"password", "passwd", "pwd", "secret", "api_key", "apikey", "api-key", "access_key", "accesskey", "access-key",
	"private_key", "privatekey", "private-key", "auth_token", "authtoken", "auth-token", "contraseña", "contrasena"}

// Label es el nombre del tipo de hallazgo que ve la persona.
func Label(id string) string {
	for _, r := range rules {
		if r.id == id {
			return r.label
		}
	}
	return "Clave"
}

// Advice es qué hacer con un hallazgo de ese tipo.
func Advice(id string) string {
	for _, r := range rules {
		if r.id == id {
			return r.advice
		}
	}
	return revoke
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
	for _, r := range rules {
		if r.only != nil && !r.only(p) {
			continue
		}
		if r.each(p, text, &lower, func(at, end int) bool {
			v := text[at:end]
			if r.id == "private-key" {
				v = squash(v)
			}
			// Un valor que ya contó otra regla (o que lo contiene) no se repite con la genérica.
			if seen[v] || r.id == "password" && containsAny(v, seen) {
				return true
			}
			if len(all) == maxValues {
				full = true
				return false
			}
			// Una copia: un trozo del texto retendría el archivo entero mientras viva el hallazgo.
			v = strings.Clone(v)
			seen[v] = true
			m := Match{Rule: r.id, value: v}
			for _, pre := range r.prefixes {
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

// each llama a f por cada coincidencia válida de la regla en text, cuyo valor es text[at:end], hasta que f diga que no. lower
// guarda entre reglas el texto en minúsculas. Dice si se llenó el tope de coincidencias.
func (r rule) each(p, text string, lower *string, f func(at, end int) bool) (full bool) {
	hay := text
	if r.fold {
		if *lower == "" {
			*lower = strings.ToLower(text)
		}
		hay = *lower
	}
	if !slices.ContainsFunc(r.anchors, func(a string) bool { return strings.Contains(hay, a) }) {
		return false
	}
	locs := r.re.FindAllStringSubmatchIndex(text, maxRaw)
	for _, loc := range locs {
		sub := make([]string, len(loc)/2)
		for i := range sub {
			if loc[2*i] >= 0 {
				sub[i] = text[loc[2*i]:loc[2*i+1]]
			}
		}
		at, end := loc[2*r.group], loc[2*r.group+1]
		if v := sub[r.group]; v == "" || !r.valid(v, p, sub) {
			continue
		}
		if !f(at, end) {
			break
		}
	}
	return len(locs) == maxRaw
}

func containsAny(v string, seen map[string]bool) bool {
	for s := range seen {
		if strings.Contains(v, s) {
			return true
		}
	}
	return false
}

var squashRepl = strings.NewReplacer(`\r`, "", `\n`, "", "\r", "", "\n", "", " ", "", "\t", "")

// squash quita de una clave PEM los saltos, escritos o de verdad, y los espacios.
func squash(v string) string { return squashRepl.Replace(v) }

// placeholder dice si un valor es de ejemplo o de relleno.
func placeholder(v string) bool {
	l := strings.ToLower(v)
	for _, w := range []string{"example", "ejemplo", "placeholder", "changeme", "change_me", "change-me", "your", "dummy", "fake",
		"xxxx", "****", "....", "redacted", "sample"} {
		if strings.Contains(l, w) {
			return true
		}
	}
	distinct := map[rune]bool{}
	var prev rune
	run := 0
	for _, c := range v {
		distinct[c] = true
		if c == prev {
			run++
		} else {
			prev, run = c, 1
		}
		if run >= 8 {
			return true
		}
	}
	return len(distinct) < 5
}

func notPlaceholder(v, _ string, _ []string) bool { return !placeholder(v) }

// testPath son rutas donde las contraseñas suelen ser de mentira: pruebas, datos de prueba, ejemplos y documentación.
func testPath(p string) bool {
	l := "/" + strings.ToLower(p)
	for _, part := range []string{"/test/", "/tests/", "/testdata/", "/fixtures/", "/__tests__/", "/spec/", "/docs/", "/examples/",
		"_test.", ".test.", ".spec.", ".example", ".sample", ".template", ".dist", "/test_"} {
		if strings.Contains(l, part) {
			return true
		}
	}
	switch path.Ext(l) {
	case ".md", ".mdx", ".rst", ".adoc":
		return true
	}
	return false
}

func envFile(p string) bool {
	b := path.Base(p)
	return b == ".env" || strings.HasPrefix(b, ".env.") || strings.HasSuffix(b, ".env")
}

var commonPasswords = []string{"password", "passwd", "secret", "postgres", "mysql", "admin", "root", "contraseña"}

func validURL(v, p string, sub []string) bool {
	if testPath(p) || placeholder(v) || strings.ContainsAny(v[:1], "${%") || slices.Contains(commonPasswords, strings.ToLower(v)) {
		return false
	}
	return !localHost(sub[2])
}

// localHost dice si el servidor es el de desarrollo de quien escribe o el nombre de un servicio de compose.
func localHost(h string) bool {
	h = strings.ToLower(strings.Trim(h, "."))
	if strings.HasPrefix(h, "[") {
		return h == "[::1]"
	}
	if !strings.Contains(h, ".") || strings.HasPrefix(h, "127.") || h == "0.0.0.0" || h == "host.docker.internal" {
		return true
	}
	for _, s := range []string{".local", ".test", ".localhost", ".example", "example.com", "example.org"} {
		if strings.HasSuffix(h, s) {
			return true
		}
	}
	return false
}

var (
	identifierRE = regexp.MustCompile(`^[A-Za-z]+[0-9]{0,3}(?:[._\-:/]+[A-Za-z]+[0-9]{0,3})+$`)
	uuidRE       = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
)

// validPassword exige que el valor parezca de verdad una clave: largo, con tres clases de caracteres y poco repetitivo, y que no
// sea una plantilla, una ruta, una dirección ni el nombre de otra cosa.
func validPassword(v, p string, _ []string) bool {
	if testPath(p) || placeholder(v) || identifierRE.MatchString(v) || uuidRE.MatchString(v) {
		return false
	}
	if strings.ContainsAny(v[:1], "${<%/@") || strings.HasPrefix(v, "./") || strings.HasPrefix(v, "../") {
		return false
	}
	for _, s := range []string{"://", "${", "{{", "%s", "%v", "()"} {
		if strings.Contains(v, s) {
			return false
		}
	}
	l := strings.ToLower(v)
	if strings.Contains(l, "password") || strings.Contains(l, "contraseña") || strings.Contains(l, "secret") {
		return false
	}
	var lower, upper, digit, other int
	count := map[rune]int{}
	n := 0
	for _, c := range v {
		count[c]++
		n++
		switch {
		case unicode.IsLower(c):
			lower = 1
		case unicode.IsUpper(c):
			upper = 1
		case unicode.IsDigit(c):
			digit = 1
		default:
			other = 1
		}
	}
	entropy := 0.0
	for _, k := range count {
		f := float64(k) / float64(n)
		entropy -= f * math.Log2(f)
	}
	return lower+upper+digit+other >= 3 && entropy >= 3.0
}
