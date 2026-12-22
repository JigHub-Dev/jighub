package osv

// Orden de versiones de cada ecosistema: semver 2.0 (npm, Go, crates.io, NuGet con su cuarto número), PEP 440 (PyPI),
// Gem::Version (RubyGems), version_compare de Composer (Packagist). El de Maven está en maven.go.

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
)

// comparator ordena dos versiones; ok es falso si alguna no se entiende.
type comparator func(a, b string) (c int, ok bool)

// Compare ordena dos versiones de un ecosistema; ok es falso si alguna no se entiende.
func Compare(ecosystem, a, b string) (c int, ok bool) { return comparatorFor(ecosystem)(a, b) }

// maxVersionLen acota lo que se intenta entender: ninguna versión real se acerca.
const maxVersionLen = 256

func comparatorFor(ecosystem string) comparator {
	switch ecosystem {
	case NPM, Go, Crates:
		return ordered(func(s string) (semver, bool) { return parseSemver(s, 3) }, compareSemver)
	case NuGet: // admite un cuarto número y no distingue mayúsculas
		return ordered(func(s string) (semver, bool) { return parseSemver(strings.ToLower(s), 4) }, compareSemver)
	case PyPI:
		return ordered(parsePEP440, comparePEP440)
	case RubyGems:
		return ordered(parseGem, compareGem)
	case Maven:
		return ordered(parseMaven, compareMaven)
	case Packagist:
		return ordered(parseComposer, compareComposer)
	}
	return func(string, string) (int, bool) { return 0, false }
}

// ordered une la lectura y la comparación de un tipo de versión.
func ordered[T any](parse func(string) (T, bool), compare func(T, T) int) comparator {
	return func(a, b string) (int, bool) {
		if len(a) > maxVersionLen || len(b) > maxVersionLen {
			return 0, false
		}
		va, ok := parse(strings.TrimSpace(a))
		if !ok {
			return 0, false
		}
		vb, ok := parse(strings.TrimSpace(b))
		if !ok {
			return 0, false
		}
		return compare(va, vb), true
	}
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// compareNum compara dos tiras de cifras de cualquier largo; vacía vale 0.
func compareNum(a, b string) int {
	a, b = strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0")
	return cmp.Or(cmp.Compare(len(a), len(b)), strings.Compare(a, b))
}

// compareRelease compara los números de una versión; los que faltan valen 0.
func compareRelease(a, b []string) int {
	for i := range max(len(a), len(b)) {
		var x, y string
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if c := compareNum(x, y); c != 0 {
			return c
		}
	}
	return 0
}

// ---- semver ----

type semver struct{ release, pre []string }

var semverIdent = regexp.MustCompile(`^[0-9A-Za-z-]+$`)

// parseSemver admite «v» delante y números de menos («1.2»); los metadatos tras «+» no cuentan.
func parseSemver(s string, numbers int) (semver, bool) {
	s = strings.TrimPrefix(s, "v")
	s, _, _ = strings.Cut(s, "+")
	core, pre, hasPre := strings.Cut(s, "-")
	v := semver{release: strings.Split(core, ".")}
	if len(v.release) > numbers || slices.ContainsFunc(v.release, func(p string) bool { return !isDigits(p) }) {
		return v, false
	}
	if hasPre {
		v.pre = strings.Split(pre, ".")
		if slices.ContainsFunc(v.pre, func(p string) bool { return !semverIdent.MatchString(p) }) {
			return v, false
		}
	}
	return v, true
}

func compareSemver(a, b semver) int {
	if c := compareRelease(a.release, b.release); c != 0 {
		return c
	}
	if len(a.pre) == 0 || len(b.pre) == 0 { // sin preversión va después
		return cmp.Compare(len(b.pre), len(a.pre))
	}
	return slices.CompareFunc(a.pre, b.pre, func(x, y string) int {
		nx, ny := isDigits(x), isDigits(y)
		switch {
		case nx && ny:
			return compareNum(x, y)
		case nx:
			return -1
		case ny:
			return 1
		}
		return strings.Compare(x, y)
	})
}

// ---- PEP 440 ----

var pep440 = regexp.MustCompile(`^v?(?:([0-9]+)!)?([0-9]+(?:\.[0-9]+)*)` +
	`(?:[-_.]?(alpha|a|beta|b|preview|pre|c|rc)[-_.]?([0-9]+)?)?` +
	`(?:-([0-9]+)|[-_.]?(post|rev|r)[-_.]?([0-9]+)?)?` +
	`(?:[-_.]?(dev)[-_.]?([0-9]+)?)?` +
	`(?:\+([a-z0-9]+(?:[-_.][a-z0-9]+)*))?$`)

type pyVersion struct {
	epoch    string
	release  []string
	preRank  int // 0: solo «dev» (antes que toda preversión); 1 a, 2 b, 3 rc; 4: final
	pre      string
	hasPost  bool
	post     string
	hasDev   bool
	dev      string
	hasLocal bool
	local    []string
}

func parsePEP440(s string) (pyVersion, bool) {
	m := pep440.FindStringSubmatch(strings.ToLower(s))
	if m == nil {
		return pyVersion{}, false
	}
	v := pyVersion{epoch: m[1], release: strings.Split(m[2], "."), preRank: 4, pre: m[4], hasDev: m[8] != "", dev: m[9]}
	v.hasPost = m[5] != "" || m[6] != ""
	v.post = m[5] + m[7]
	switch m[3] {
	case "a", "alpha":
		v.preRank = 1
	case "b", "beta":
		v.preRank = 2
	case "c", "rc", "pre", "preview":
		v.preRank = 3
	default:
		if v.hasDev && !v.hasPost {
			v.preRank = 0
		}
	}
	if m[10] != "" {
		v.hasLocal, v.local = true, pypiSeparators.Split(m[10], -1)
	}
	return v, true
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func comparePEP440(a, b pyVersion) int {
	if c := cmp.Or(compareNum(a.epoch, b.epoch), compareRelease(a.release, b.release), cmp.Compare(a.preRank, b.preRank),
		compareNum(a.pre, b.pre), cmp.Compare(boolInt(a.hasPost), boolInt(b.hasPost)), compareNum(a.post, b.post),
		// sin «dev» va después
		cmp.Compare(boolInt(b.hasDev), boolInt(a.hasDev)), compareNum(a.dev, b.dev),
		cmp.Compare(boolInt(a.hasLocal), boolInt(b.hasLocal))); c != 0 {
		return c
	}
	return slices.CompareFunc(a.local, b.local, func(x, y string) int {
		nx, ny := isDigits(x), isDigits(y)
		switch {
		case nx && ny:
			return compareNum(x, y)
		case nx:
			return 1
		case ny:
			return -1
		}
		return strings.Compare(x, y)
	})
}

// ---- Gem::Version ----

var (
	gemCorrect = regexp.MustCompile(`^[0-9]+(\.[0-9a-zA-Z]+)*(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$`)
	gemSegment = regexp.MustCompile(`[0-9]+|[a-zA-Z]+`)
)

// parseGem da los segmentos canónicos: la parte numérica y la que empieza en la primera letra, cada una sin ceros al final.
func parseGem(s string) ([]string, bool) {
	if !gemCorrect.MatchString(s) {
		return nil, false
	}
	segments := gemSegment.FindAllString(strings.ReplaceAll(s, "-", ".pre."), -1)
	text := slices.IndexFunc(segments, func(p string) bool { return !isDigits(p) })
	if text < 0 {
		text = len(segments)
	}
	trim := func(l []string) []string {
		for len(l) > 0 && isDigits(l[len(l)-1]) && strings.Trim(l[len(l)-1], "0") == "" {
			l = l[:len(l)-1]
		}
		return l
	}
	return append(slices.Clone(trim(segments[:text])), trim(segments[text:])...), true
}

func compareGem(a, b []string) int {
	for i := range max(len(a), len(b)) {
		x, y := "0", "0"
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		nx, ny := isDigits(x), isDigits(y)
		var c int
		switch {
		case nx && ny:
			c = compareNum(x, y)
		case nx:
			c = 1
		case ny:
			c = -1
		default:
			c = strings.Compare(x, y)
		}
		if c != 0 {
			return c
		}
	}
	return 0
}

// ---- Composer ----

var composer = regexp.MustCompile(`^v?([0-9]+(?:\.[0-9]+)*)` +
	`(?:[._-]?(dev|alpha|a|beta|b|rc|patch|pl|p|stable)(?:[._-]?([0-9]+(?:\.[0-9]+)*))?)?` +
	`(?:[._-]?(dev))?$`)

type composerVersion struct {
	release []string
	rank    int // dev < alpha < beta < RC < estable < patch
	number  []string
	dev     bool // «-dev» tras el modificador: antes que sin él
}

func parseComposer(s string) (composerVersion, bool) {
	s, _, _ = strings.Cut(strings.ToLower(s), "+")
	m := composer.FindStringSubmatch(s)
	if m == nil {
		return composerVersion{}, false
	}
	v := composerVersion{release: strings.Split(m[1], "."), rank: 4, dev: m[4] != ""}
	switch m[2] {
	case "dev":
		v.rank = 0
	case "a", "alpha":
		v.rank = 1
	case "b", "beta":
		v.rank = 2
	case "rc":
		v.rank = 3
	case "p", "pl", "patch":
		v.rank = 5
	}
	if m[3] != "" {
		v.number = strings.Split(m[3], ".")
	}
	return v, true
}

func compareComposer(a, b composerVersion) int {
	return cmp.Or(compareRelease(a.release, b.release), cmp.Compare(a.rank, b.rank), compareRelease(a.number, b.number),
		cmp.Compare(boolInt(b.dev), boolInt(a.dev)))
}
