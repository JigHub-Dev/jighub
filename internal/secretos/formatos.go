// Package secretos es la única definición de lo que jighub reconoce como una clave o una contraseña escrita: la usan el freno
// de lo que se escribe o propone (internal/escritura) y la revisión de claves (internal/claves). De jighub solo depende de los
// textos en sus dos idiomas.
//
// Para mirar un texto, Detectar: dice tipo y línea. Ninguna función devuelve el valor encontrado (Formato.Buscar da
// posiciones del texto que quien llama ya tiene) y nada de aquí escribe contenido en logs ni en errores.
package secretos

import (
	"math"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// Formato es una forma de clave o de contraseña que se reconoce.
type Formato struct {
	ID      string       // el tipo de un hallazgo; hay dos entradas «private-key» y dos «password»
	Nombre  idioma.Texto // lo que ve la persona: «Clave de acceso de AWS»
	Parece  idioma.Texto // lo mismo para una frase: «parece una clave de acceso de AWS»
	Consejo idioma.Texto // qué hacer con ella
	// Prefijos son los prefijos públicos del formato: solo entonces una pista puede enseñar algo del valor.
	Prefijos []string

	// anchors son textos sin los que la expresión no puede coincidir: se comprueban antes. Con fold, sin distinguir mayúsculas.
	anchors []string
	fold    bool
	// multi: puede ocupar varias líneas. Los demás se buscan línea a línea, solo en las que traen un ancla.
	multi bool
	re    *regexp.Regexp
	group int // el grupo de re que es el valor
	only  func(ruta string) bool
	valid func(value, ruta string, sub []string) bool
}

// RevocaEnProveedor es el consejo de los formatos sin uno propio y de un tipo que ya no se reconoce.
var RevocaEnProveedor = textos.CuentasTokensRevocaEnProveedor

var revoke = RevocaEnProveedor

const (
	privateKey = "private-key"
	password   = "password"

	// pemBegin es la cabecera de una clave privada; quote, una comilla; esc, saltos de línea escritos («\n», también escapados
	// otra vez); next, el paso de una línea entre comillas a la siguiente.
	pemBegin = `-----BEGIN (?:[A-Z0-9]+ )*PRIVATE KEY(?: BLOCK)?-----`
	quote    = "[\"'`]"
	esc      = `(?:\\{1,4}[rn])*`
	next     = `[ \t]*[+,.\\]?[ \t]*\r?\n[ \t]*`
)

var (
	keyLabel  = textos.CuentasTokensPrivada
	keyParece = textos.CuentasTokensPrivadaFrase
	keyAdvice = textos.CuentasTokensPrivadaConsejo

	passwordLabel  = textos.CuentasTokensContra
	passwordParece = textos.CuentasTokensContraFrase
	passwordAdvice = textos.CuentasTokensContraConsejo
)

// Formatos son todos, en orden: cuando dos reconocen lo mismo gana el primero, y las contraseñas escritas van al final.
var Formatos = []*Formato{
	{ID: "aws", Nombre: textos.CuentasTokensAWS, Parece: textos.CuentasTokensAWSFrase,
		Consejo: textos.CuentasTokensAWSConsejo,
		anchors: []string{"AKIA", "ASIA"}, re: regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`), Prefijos: []string{"AKIA", "ASIA"}, valid: notPlaceholder},
	{ID: "github", Nombre: textos.CuentasTokensGitHub, Parece: textos.CuentasTokensGitHubFrase, Consejo: revoke,
		anchors:  []string{"ghp_", "gho_", "ghu_", "ghs_", "ghr_", "github_pat_"},
		re:       regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{36,255}|github_pat_[A-Za-z0-9_]{60,255})\b`),
		Prefijos: []string{"ghp_", "gho_", "ghu_", "ghs_", "ghr_", "github_pat_"}, valid: notPlaceholder},
	{ID: "gitlab", Nombre: textos.CuentasTokensGitLab, Parece: textos.CuentasTokensGitLabFrase, Consejo: revoke, anchors: []string{"glpat-"},
		re: regexp.MustCompile(`\bglpat-[0-9A-Za-z_\-]{20,255}`), Prefijos: []string{"glpat-"}, valid: notPlaceholder},
	{ID: "stripe", Nombre: textos.CuentasTokensStripe, Parece: textos.CuentasTokensStripeFrase,
		Consejo: textos.CuentasTokensStripeConsejo,
		anchors: []string{"_live_"}, re: regexp.MustCompile(`\b(?:sk|rk)_live_[0-9A-Za-z]{20,255}\b`), Prefijos: []string{"sk_live_", "rk_live_"}, valid: notPlaceholder},
	{ID: "slack", Nombre: textos.CuentasTokensSlack, Parece: textos.CuentasTokensSlackFrase, Consejo: revoke, anchors: []string{"xox"},
		re: regexp.MustCompile(`\bxox[baprs]-[0-9A-Za-z\-]{20,255}`), Prefijos: []string{"xoxb-", "xoxa-", "xoxp-", "xoxr-", "xoxs-"}, valid: notPlaceholder},
	{ID: "slack-webhook", Nombre: textos.CuentasTokensSlackWeb, Parece: textos.CuentasTokensSlackWebFrase, Consejo: textos.CuentasTokensSlackWebHaz,
		anchors: []string{"hooks.slack.com/services/"},
		re:      regexp.MustCompile(`https://hooks\.slack\.com/services/T[A-Z0-9]{6,20}/B[A-Z0-9]{6,20}/[A-Za-z0-9]{20,64}`), valid: notPlaceholder},
	{ID: "google", Nombre: textos.CuentasTokensGoogle, Parece: textos.CuentasTokensGoogleFrase,
		Consejo: textos.CuentasTokensGoogleConsejo,
		anchors: []string{"AIza"}, re: regexp.MustCompile(`\bAIza[0-9A-Za-z_\-]{35}`), Prefijos: []string{"AIza"}, valid: notPlaceholder},
	{ID: "anthropic", Nombre: textos.CuentasTokensAnthropic, Parece: textos.CuentasTokensAnthropicFrase, Consejo: revoke, anchors: []string{"sk-ant-"},
		re: regexp.MustCompile(`\bsk-ant-[A-Za-z0-9_\-]{32,255}`), Prefijos: []string{"sk-ant-"}, valid: notPlaceholder},
	{ID: "openai", Nombre: textos.CuentasTokensOpenAI, Parece: textos.CuentasTokensOpenAIFrase, Consejo: revoke,
		anchors: []string{"sk-proj-", "sk-svcacct-", "sk-admin-"},
		re:      regexp.MustCompile(`\bsk-(?:proj|svcacct|admin)-[A-Za-z0-9_\-]{40,255}`), Prefijos: []string{"sk-proj-", "sk-svcacct-", "sk-admin-"}, valid: notPlaceholder},
	{ID: "npm", Nombre: textos.CuentasTokensNpm, Parece: textos.CuentasTokensNpmFrase, Consejo: revoke, anchors: []string{"npm_"}, re: regexp.MustCompile(`\bnpm_[A-Za-z0-9]{36}\b`),
		Prefijos: []string{"npm_"}, valid: notPlaceholder},
	{ID: "jighub", Nombre: textos.CuentasTokensJighub, Parece: textos.CuentasTokensJighubFrase,
		Consejo: textos.CuentasTokensJighubConsejo, anchors: []string{"jh_"},
		re:       regexp.MustCompile(`\bjh_(?:pat|agt|oat|ort|oac|ocs|scim|inv|dvc)_[0-9A-Za-z]{30,255}\b`),
		Prefijos: []string{"jh_pat_", "jh_agt_", "jh_oat_", "jh_ort_", "jh_oac_", "jh_ocs_", "jh_scim_", "jh_inv_", "jh_dvc_"}, valid: notPlaceholder},
	// Una clave privada es la cabecera con su cuerpo debajo: la cabecera sola (código que la busca, documentación) no lo es.
	{ID: privateKey, Nombre: keyLabel, Parece: keyParece, Consejo: keyAdvice,
		anchors: []string{"PRIVATE KEY"}, multi: true, group: 1, valid: keyLength,
		re: regexp.MustCompile(pemBegin + `(?:[ \t]*(?:\r?\n|\\{1,4}[rn]))+(?:[ \t]*[A-Za-z][A-Za-z\-]*: [^\r\n\\]*(?:[ \t]*(?:\r?\n|\\{1,4}[rn]))+)*` +
			`[ \t]*((?:[A-Za-z0-9+/=]+(?:\r?\n|\\r|\\n|[ \t])+)*[A-Za-z0-9+/=]+)`)},
	// La misma escrita en el código como trozos entre comillas, uno por línea.
	{ID: privateKey, Nombre: keyLabel, Parece: keyParece, Consejo: keyAdvice,
		anchors: []string{"PRIVATE KEY"}, multi: true, group: 1, valid: keyLength,
		re: regexp.MustCompile(pemBegin + esc + quote + next + quote + `(?:(?:[A-Za-z][A-Za-z\-]*: [^\r\n\\"']*)?` + esc + quote + next + quote + `)*` +
			`([A-Za-z0-9+/=]{40,}(?:` + esc + quote + `?` + next + quote + `?[A-Za-z0-9+/=]+)*)`)},
	{ID: "db-url", Nombre: textos.CuentasTokensBaseURL, Parece: textos.CuentasTokensBaseURLFrase,
		Consejo: textos.CuentasTokensBaseURLConsejo,
		anchors: []string{"://"}, group: 1, valid: validURL,
		re: regexp.MustCompile("\\b(?:postgres(?:ql)?|mysql|mariadb|mongodb(?:\\+srv)?|rediss?|amqps?)://[^\\s:/@'\"`<>]*:([^\\s@'\"`<>/]{6,256})@([A-Za-z0-9.\\-]{1,253}|\\[[0-9a-fA-F:]{2,45}\\])")},
	{ID: password, Nombre: passwordLabel, Parece: passwordParece, Consejo: passwordAdvice, fold: true, anchors: secretWords, group: 1, valid: validPassword,
		re: regexp.MustCompile(`(?i)[A-Za-z0-9_.\-]{0,40}(?:password|passwd|pwd|secret|api[_\-]?key|access[_\-]?key|private[_\-]?key|auth[_\-]?token|contraseña|contrasena)` +
			`[A-Za-z0-9_.\-]{0,20}["']?[ \t]{0,8}(?::=|=>|=|:)[ \t]{0,8}["']([^"' \t\r\n]{12,200})["']`)},
	// En un .env el valor no lleva comillas.
	{ID: password, Nombre: passwordLabel, Parece: passwordParece, Consejo: passwordAdvice,
		anchors: []string{"PASSWORD", "PASSWD", "SECRET", "TOKEN", "API_KEY", "PRIVATE_KEY"}, group: 1, valid: validPassword, only: envFile,
		re: regexp.MustCompile(`(?m)^[ \t]{0,8}(?:export[ \t]+)?[A-Z0-9_]{0,40}(?:PASSWORD|PASSWD|SECRET|TOKEN|API_KEY|PRIVATE_KEY)[A-Z0-9_]{0,20}=([^ \t\r\n#'"][^ \t\r\n'"]{11,199})[ \t]*\r?$`)},
}

var secretWords = []string{"password", "passwd", "pwd", "secret", "api_key", "apikey", "api-key", "access_key", "accesskey", "access-key",
	"private_key", "privatekey", "private-key", "auth_token", "authtoken", "auth-token", "contraseña", "contrasena"} // idioma: no: palabras que se buscan

// Por es el primer formato de ese tipo; nil si no hay ninguno.
func Por(id string) *Formato {
	for _, f := range Formatos {
		if f.ID == id {
			return f
		}
	}
	return nil
}

// Aplica dice si el formato se busca en un archivo con esa ruta. Buscar no lo mira: quien tapa lo que se va a enseñar usa
// todos los formatos.
func (f *Formato) Aplica(ruta string) bool { return f.only == nil || f.only(ruta) }

// Buscar llama a cada por cada coincidencia válida en texto, cuyo valor es texto[ini:fin], hasta que diga que no. La ruta
// decide las excepciones (las contraseñas de las pruebas). minusculas guarda entre formatos el texto en minúsculas. Mira como
// mucho tope coincidencias (sin tope si es negativo) y dice si se llenó.
func (f *Formato) Buscar(ruta, texto string, tope int, minusculas *string, cada func(ini, fin int) bool) (lleno bool) {
	return f.search(ruta, texto, tope, minusculas, func(_, ini, fin int) bool { return cada(ini, fin) })
}

// search es Buscar diciendo además dónde empieza la coincidencia entera.
func (f *Formato) search(p, text string, limit int, lower *string, each func(start, ini, end int) bool) (full bool) {
	hay := text
	if f.fold {
		if *lower == "" {
			*lower = strings.ToLower(text)
		}
		hay = *lower
	}
	if !f.anchored(hay) {
		return false
	}
	n, more := 0, true
	look := func(base int, part string) {
		left := -1
		if limit >= 0 {
			left = limit - n
		}
		locs := f.re.FindAllStringSubmatchIndex(part, left)
		n += len(locs)
		for _, loc := range locs {
			if !more {
				return
			}
			sub := make([]string, len(loc)/2)
			for i := range sub {
				if loc[2*i] >= 0 {
					sub[i] = part[loc[2*i]:loc[2*i+1]]
				}
			}
			ini, end := loc[2*f.group], loc[2*f.group+1]
			if v := sub[f.group]; v == "" || !f.valid(v, p, sub) || invented(v, f.Prefijos) {
				continue
			}
			more = each(base+loc[0], base+ini, base+end)
		}
	}
	if f.multi {
		look(0, text)
		return limit >= 0 && n >= limit
	}
	// Línea a línea: en un archivo grande la expresión es mucho más lenta que buscar el ancla.
	for base := 0; base < len(text) && more && (limit < 0 || n < limit); {
		end := len(text)
		if i := strings.IndexByte(text[base:], '\n'); i >= 0 {
			end = base + i
		}
		line := text[base:end]
		seen := line
		if f.fold {
			seen = strings.ToLower(line)
		}
		if f.anchored(seen) {
			look(base, line)
		}
		base = end + 1
	}
	return limit >= 0 && n >= limit
}

func (f *Formato) anchored(hay string) bool {
	return slices.ContainsFunc(f.anchors, func(a string) bool { return strings.Contains(hay, a) })
}

var joinRepl = strings.NewReplacer(`\r`, "", `\n`, "", "\r", "", "\n", "", " ", "", "\t", "")

// Juntar quita de una clave PEM los saltos, escritos o de verdad, y los espacios.
func Juntar(v string) string { return joinRepl.Replace(v) }

func keyLength(v, _ string, _ []string) bool { return len(Juntar(v)) >= 48 }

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

// invented dice si lo que sigue al prefijo público de un token está escrito a mano: menos de 5 caracteres distintos o 6
// seguidos en orden («012345», «abcdef»), que al azar no salen. Son los tokens de mentira de las pruebas. No se aplica a las
// contraseñas: una floja sigue siendo de verdad.
func invented(v string, prefixes []string) bool {
	for _, p := range prefixes {
		body, ok := strings.CutPrefix(v, p)
		if !ok {
			continue
		}
		distinct := map[rune]bool{}
		var prev rune
		run := 0
		for _, c := range body {
			distinct[c] = true
			if c == prev+1 {
				run++
			} else {
				run = 1
			}
			prev = c
			if run >= 6 {
				return true
			}
		}
		return len(distinct) < 5
	}
	return false
}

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

var commonPasswords = []string{"password", "passwd", "secret", "postgres", "mysql", "admin", "root", "contraseña"} // idioma: no: palabras que se buscan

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
	if strings.Contains(l, "password") || strings.Contains(l, "contraseña") || strings.Contains(l, "secret") { // idioma: no: palabra que se busca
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

var sensitiveNames = regexp.MustCompile(`(?i)^(\.env(\..*)?|.*\.(pem|key|p12|pfx|ppk|jks|keystore)|id_(rsa|dsa|ecdsa|ed25519)|credentials(\..*)?|.*\.credentials|secrets?\.(json|ya?ml|toml|env|txt)|service[-_]?account.*\.json|\.(npmrc|netrc|pgpass|htpasswd))$`)

// NombreSensible dice si un nombre de archivo (sin carpetas) es de los que suelen guardar secretos.
func NombreSensible(base string) bool { return sensitiveNames.MatchString(base) }
