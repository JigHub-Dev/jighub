// Package citrust reúne las reglas de las políticas de confianza de la identidad de CI: qué emisores se conocen, qué patrones de
// claims se aceptan y cómo se comparan, y qué alcance y duración puede tener el token que jighub entrega a cambio.
//
// Es lógica pura, sin base ni red: la usan internal/accounts (validar al crear), internal/tokens (decidir en el intercambio) y la
// pantalla (explicar). Una política dice «un token de este emisor, para esta audiencia, con estos claims, es este agente».
//
// Patrones de un claim. Un patrón es un texto exacto o un prefijo que acaba en «*». El «*» solo vale como último carácter y el
// prefijo debe acabar en «:» o «/» (el límite de un tramo) y tener al menos seis caracteres: así `repo:acme/*` casa con todos
// los repositorios de acme, pero `repo:acme*` no casaría con `repo:acme-evil/app`, y `*` o `re*` se rechazan porque aceptarían
// casi cualquier token del emisor. Los emisores conocidos añaden su propia forma mínima (ver minPrefix).
package citrust

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// refuse es un «no» con datos: Error() va en español y textos.EntregaAMensaje lo escribe en el idioma de quien lo lee.
func refuse(f textos.EntregaAFrase) error { return textos.EntregaAConFrase(errors.New(f.ES()), f) }

// Emisores conocidos.
const (
	GitHubIssuer = "https://token.actions.githubusercontent.com"
	GitLabIssuer = "https://gitlab.com"

	KindGitHub = "github"
	KindGitLab = "gitlab"
	KindCustom = "custom"
)

// Límites. MaxTTL es lo que jigd admite de un token (exp − iat ≤ 300, docs/PETICIONES-A-JIG.md A1); si jig lo ensancha para
// identidades de carga de trabajo, se sube aquí y nada más.
const (
	MinTTL     = 60 * time.Second
	MaxTTL     = 300 * time.Second
	DefaultTTL = MaxTTL

	MaxPolicies   = 100 // políticas por organización
	maxPatterns   = 10  // patrones por claim
	maxConditions = 8   // claims con condición
	maxPatternLen = 256
	minPrefixLen  = 6
)

// Issuer es un emisor que la pantalla ofrece ya escrito.
type Issuer struct {
	Key    string
	Label  string
	URL    string
	Hint   idioma.Texto // en qué se fija la política
	SubEx  string       // ejemplo de `sub`
	AudEx  string       // cómo pide el token con esa audiencia
	ExtraC string       // ejemplo de condición extra
}

// Known son los emisores conocidos. «custom» no está: lleva la dirección que escriba la persona.
var Known = []Issuer{
	{Key: KindGitHub, Label: "GitHub Actions", URL: GitHubIssuer,
		Hint:  textos.EntregaAPistaGitHub,
		SubEx: "repo:acme/app:ref:refs/heads/main", ExtraC: "repository_owner = acme"},
	{Key: KindGitLab, Label: "GitLab.com", URL: GitLabIssuer,
		Hint:  textos.EntregaAPistaGitLab,
		SubEx: "project_path:acme/app:ref_type:branch:ref:main", ExtraC: "namespace_path = acme"},
}

// KindOf dice si una dirección es de un emisor conocido.
func KindOf(issuer string) string {
	switch strings.TrimRight(issuer, "/") {
	case GitHubIssuer:
		return KindGitHub
	case GitLabIssuer:
		return KindGitLab
	}
	return KindCustom
}

// KnownByKey devuelve el emisor conocido de esa clave.
func KnownByKey(key string) (Issuer, bool) {
	for _, k := range Known {
		if k.Key == key {
			return k, true
		}
	}
	return Issuer{}, false
}

// Grantable son las acciones que el canje reconoce en una política, también en las que ya existen. Nunca aprobar zonas protegidas
// ni ajustar el proyecto, y tampoco crear proyectos ni ver la organización. Lo que puede pedir una política nueva es Offered.
var Grantable = []authz.Action{authz.ProjectRead, authz.ProjectComment, authz.ProjectPropose, authz.ProjectLand, authz.ProjectChecks, authz.ProjectDeploy, authz.PackageRead, authz.PackagePublish}

// IsGrantable dice si una política puede dar esa acción.
func IsGrantable(a authz.Action) bool {
	for _, g := range Grantable {
		if g == a {
			return true
		}
	}
	return false
}

// Offered son las acciones que puede pedir una política nueva. Faltan comentar, reportar comprobaciones y apuntar despliegues:
// el token para jigd solo lleva leer y entrar cambios, el del registro solo paquetes, y la API de jighub no admite ninguno de
// los dos. Las políticas que ya las tienen se quedan como están: por eso siguen en Grantable.
var Offered = []authz.Action{authz.ProjectRead, authz.ProjectPropose, authz.ProjectLand, authz.PackageRead, authz.PackagePublish}

// NormalizePermissions valida y ordena los permisos de una política nueva: al menos uno, todos de Offered, sin repetir.
func NormalizePermissions(in []authz.Action) ([]string, error) {
	seen := map[authz.Action]bool{}
	var out []string
	for _, a := range in {
		if !IsGrantable(a) {
			return nil, refuse(func(ctx context.Context) string { return textos.EntregaAPermisoNoDaCI.T(ctx, string(a)) })
		}
		if !slices.Contains(Offered, a) {
			return nil, refuse(func(ctx context.Context) string {
				return textos.EntregaAPermisoNoSirveCI.T(ctx, authz.ActionLabelIn(ctx, a), string(a))
			})
		}
		if !seen[a] {
			seen[a] = true
			out = append(out, string(a))
		}
	}
	if len(out) == 0 {
		return nil, idioma.NuevoError(textos.EntregaAEligePermiso)
	}
	sort.Strings(out)
	return out, nil
}

// ClampTTL valida la vida del token de jighub; 0 es la predeterminada.
func ClampTTL(secs int) (time.Duration, error) {
	if secs == 0 {
		return DefaultTTL, nil
	}
	d := time.Duration(secs) * time.Second
	if d < MinTTL || d > MaxTTL {
		return 0, refuse(func(ctx context.Context) string {
			return textos.EntregaAVidaToken.T(ctx, int(MinTTL/time.Second), int(MaxTTL/time.Second))
		})
	}
	return d, nil
}

// ---- patrones y condiciones ----

// Conditions son las condiciones de una política: por claim, los patrones alternativos.
type Conditions map[string][]string

var claimRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)

// reservedClaims los comprueba el intercambio con sus propias reglas (firma, vigencia, audiencia, anti-replay): no se condicionan.
var reservedClaims = map[string]bool{"iss": true, "aud": true, "exp": true, "nbf": true, "iat": true, "jti": true}

// minPrefix es la forma mínima de un prefijo de `sub` en los emisores conocidos: que fije al menos el dueño del repositorio.
var minPrefix = map[string]*regexp.Regexp{
	KindGitHub: regexp.MustCompile(`^repo:[A-Za-z0-9_.-]+/`),
	KindGitLab: regexp.MustCompile(`^project_path:[A-Za-z0-9_.-]+/`),
}

// CheckPattern valida un patrón del claim de un emisor.
func CheckPattern(issuerKind, claim, pattern string) error {
	if pattern == "" {
		return idioma.NuevoError(textos.EntregaAPatronVacio)
	}
	if len(pattern) > maxPatternLen {
		return refuse(func(ctx context.Context) string { return textos.EntregaAPatronLargo.T(ctx, maxPatternLen) })
	}
	for _, r := range pattern {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return refuse(func(ctx context.Context) string { return textos.EntregaAPatronEspacio.T(ctx, pattern) })
		}
	}
	star := strings.Index(pattern, "*")
	if star < 0 {
		return nil // exacto
	}
	if pattern == "*" {
		return idioma.NuevoError(textos.EntregaAAsteriscoSolo)
	}
	if star != len(pattern)-1 || strings.Count(pattern, "*") != 1 {
		return refuse(func(ctx context.Context) string { return textos.EntregaAAsteriscoFinal.T(ctx, pattern) })
	}
	prefix := pattern[:star]
	if len(prefix) < minPrefixLen {
		return refuse(func(ctx context.Context) string { return textos.EntregaAPrefijoCorto.T(ctx, pattern) })
	}
	if last := prefix[len(prefix)-1]; last != ':' && last != '/' {
		return refuse(func(ctx context.Context) string { return textos.EntregaAPrefijoFin.T(ctx, pattern) })
	}
	if re, ok := minPrefix[issuerKind]; ok && claim == "sub" && !re.MatchString(prefix) {
		return refuse(func(ctx context.Context) string {
			return textos.EntregaAPrefijoDueno.T(ctx, pattern, KnownExample(issuerKind))
		})
	}
	return nil
}

// KnownExample es un patrón de ejemplo del emisor conocido.
func KnownExample(kind string) string {
	switch kind {
	case KindGitHub:
		return "repo:acme/*"
	case KindGitLab:
		return "project_path:acme/*"
	}
	return "repo:acme/*"
}

// MatchPattern dice si el valor cumple el patrón (exacto o prefijo con «*» final). El patrón ya pasó CheckPattern.
func MatchPattern(pattern, value string) bool {
	if strings.HasSuffix(pattern, "*") {
		return strings.HasPrefix(value, strings.TrimSuffix(pattern, "*"))
	}
	return pattern == value
}

// Parse arma las condiciones desde el formulario: `sub` lleva un patrón por línea y `extra` una condición por línea con la
// forma `claim = patrón` (varias líneas del mismo claim son alternativas). Rechaza lo peligroso con un mensaje que explica la salida.
func Parse(issuerKind, sub, extra string) (Conditions, error) {
	c := Conditions{}
	for _, line := range splitLines(sub) {
		c["sub"] = append(c["sub"], line)
	}
	for _, line := range splitLines(extra) {
		name, pat, ok := strings.Cut(line, "=")
		name, pat = strings.TrimSpace(name), strings.TrimSpace(pat)
		if !ok || name == "" || pat == "" {
			return nil, refuse(func(ctx context.Context) string { return textos.EntregaACondicionForma.T(ctx, line) })
		}
		c[name] = append(c[name], pat)
	}
	return c, c.Validate(issuerKind)
}

func splitLines(s string) []string {
	var out []string
	for _, l := range strings.FieldsFunc(s, func(r rune) bool { return r == '\n' || r == '\r' }) {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// Validate comprueba las condiciones: `sub` obligatorio, claims con nombre válido y no reservado, patrones seguros.
func (c Conditions) Validate(issuerKind string) error {
	if len(c["sub"]) == 0 {
		return idioma.NuevoError(textos.EntregaAFaltaSub)
	}
	if len(c) > maxConditions {
		return refuse(func(ctx context.Context) string { return textos.EntregaADemasiadosClaims.T(ctx, maxConditions) })
	}
	for name, pats := range c {
		if !claimRe.MatchString(name) {
			return refuse(func(ctx context.Context) string { return textos.EntregaAClaimInvalido.T(ctx, name) })
		}
		if reservedClaims[name] {
			return refuse(func(ctx context.Context) string { return textos.EntregaAClaimReservado.T(ctx, name) })
		}
		if len(pats) > maxPatterns {
			return refuse(func(ctx context.Context) string { return textos.EntregaAClaimPatrones.T(ctx, name, maxPatterns) })
		}
		for _, p := range pats {
			if err := CheckPattern(issuerKind, name, p); err != nil {
				return err
			}
		}
	}
	return nil
}

// Match dice si los claims de un token cumplen todas las condiciones: cada claim con condición debe estar y casar con alguno de
// sus patrones. Solo se comparan textos, números y booleanos; un claim ausente o de otro tipo no casa.
func (c Conditions) Match(claims map[string]any) bool {
	return len(c.Failing(claims)) == 0 && len(c["sub"]) > 0
}

// Failing devuelve los claims cuya condición no se cumple, ordenados (para explicar una prueba sin el token).
func (c Conditions) Failing(claims map[string]any) []string {
	var out []string
	for name, pats := range c {
		v, ok := claimText(claims[name])
		matched := false
		if ok {
			for _, p := range pats {
				if MatchPattern(p, v) {
					matched = true
					break
				}
			}
		}
		if !matched {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

func claimText(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, x != ""
	case bool:
		return strconv.FormatBool(x), true
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64), true
	}
	return "", false
}

// Lines devuelve las condiciones como las escribe el formulario: el `sub` y el resto, una por línea.
func (c Conditions) Lines() (sub string, extra string) {
	sub = strings.Join(c["sub"], "\n")
	names := make([]string, 0, len(c))
	for n := range c {
		if n != "sub" {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	var b strings.Builder
	for _, n := range names {
		for _, p := range c[n] {
			b.WriteString(n + " = " + p + "\n")
		}
	}
	return sub, strings.TrimRight(b.String(), "\n")
}

// ---- audiencia ----

// CheckAudience valida la audiencia que debe llevar el token de CI.
func CheckAudience(a string) error {
	if a == "" || len(a) > 512 {
		return idioma.NuevoError(textos.EntregaAEscribeAudiencia)
	}
	for _, r := range a {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return idioma.NuevoError(textos.EntregaAAudienciaEspacios)
		}
	}
	return nil
}
