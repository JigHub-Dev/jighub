package packages

import (
	"regexp"
	"strconv"
	"strings"
)

var (
	nameRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,127}$`)
	semverRe  = regexp.MustCompile(`^(0|[1-9]\d{0,14})\.(0|[1-9]\d{0,14})\.(0|[1-9]\d{0,14})(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?(\+[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$`)
	genericRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,127}$`)
	tagRe     = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9._-]{0,63}$`)
	tagLikeV  = regexp.MustCompile(`^[vV]\d`)
)

func validName(n string) bool { return nameRe.MatchString(n) && !strings.Contains(n, "..") }

// ValidSemver dice si es una versión semántica, la que pide npm.
func ValidSemver(v string) bool { return len(v) <= 128 && semverRe.MatchString(v) }

// validNPMVersion no admite «+…»: npm trata 1.0.0 y 1.0.0+x como la misma, y serviría para republicar una retirada.
func validNPMVersion(v string) bool { return ValidSemver(v) && !strings.Contains(v, "+") }

func validGenericVersion(v string) bool {
	return genericRe.MatchString(v) && !strings.Contains(v, "..") && v != "latest"
}

// ValidTag dice si sirve de etiqueta: empieza por letra y no parece un número de versión.
func ValidTag(t string) bool { return tagRe.MatchString(t) && !tagLikeV.MatchString(t) }

func prerelease(v string) bool {
	core, _, _ := strings.Cut(v, "+")
	return strings.Contains(core, "-")
}

// CompareSemver ordena dos versiones semánticas (-1, 0, 1). El sufijo tras «+» no cuenta.
func CompareSemver(a, b string) int {
	split := func(v string) (core []string, pre []string) {
		v, _, _ = strings.Cut(v, "+")
		c, p, has := strings.Cut(v, "-")
		if has {
			pre = strings.Split(p, ".")
		}
		return strings.Split(c, "."), pre
	}
	ac, ap := split(a)
	bc, bp := split(b)
	for i := 0; i < len(ac) && i < len(bc); i++ {
		if d := compareIdent(ac[i], bc[i]); d != 0 {
			return d
		}
	}
	switch {
	case len(ap) == 0 && len(bp) == 0:
		return 0
	case len(ap) == 0:
		return 1
	case len(bp) == 0:
		return -1
	}
	for i := 0; i < len(ap) && i < len(bp); i++ {
		if d := compareIdent(ap[i], bp[i]); d != 0 {
			return d
		}
	}
	return sign(len(ap) - len(bp))
}

func compareIdent(a, b string) int {
	an, aerr := strconv.ParseUint(a, 10, 64)
	bn, berr := strconv.ParseUint(b, 10, 64)
	switch {
	case aerr == nil && berr == nil:
		switch {
		case an < bn:
			return -1
		case an > bn:
			return 1
		}
		return 0
	case aerr == nil:
		return -1
	case berr == nil:
		return 1
	}
	return strings.Compare(a, b)
}

func sign(n int) int {
	switch {
	case n < 0:
		return -1
	case n > 0:
		return 1
	}
	return 0
}
