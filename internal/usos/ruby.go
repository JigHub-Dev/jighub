package usos

// Ruby. Las constantes son globales: quien usa una gema escribe `Modulo::Clase`, a veces sin `require` (lo pone Bundler). Es
// seguro si el Gemfile o el .gemspec pide la gema y además consta un `require` suyo o el módulo lleva el nombre de la gema.

import (
	"context"
	"path"
	"regexp"
	"slices"
	"strings"

	"jighub/internal/store"
	"jighub/internal/symbols"
)

const famRuby = "ruby"

var rubyFamily = family{
	langs:     []string{symbols.Ruby},
	manifests: []string{"gemfile"},
	like:      []string{"%.gemspec"},
	mayImport: []string{"require", "::"},
	origin:    rubyOrigin,
	analyzer:  rubyAnalyzer,
	external:  rubyExternal,
	brought:   func(string, string, func(string, int, int)) {},
	public:    func(_, _, _ string) bool { return true },
}

var (
	rbRequireRE = regexp.MustCompile(`(?m)^[ \t]*require[ \t]*\(?[ \t]*["']([\w./-]+)["']`)
	rbGemRE     = regexp.MustCompile(`(?m)^[ \t]*(?:gem|(?:\w+\.)?add(?:_runtime|_development)?_dependency)[ \t]*\(?[ \t]*["']([\w.-]+)["']`)
	rbNameRE    = regexp.MustCompile(`(?m)^[ \t]*\w+\.name[ \t]*=[ \t]*["']([\w.-]+)["']`)
	rbConstRE   = regexp.MustCompile(`\b[A-Z]\w*(?:::[A-Z]\w*)*`)
	rbCallRE    = regexp.MustCompile(`\b[A-Z]\w*\.([a-z_]\w*[?!]?)`)
	rbStd       = words(`set json yaml time date fileutils pathname optparse ostruct erb csv logger uri net/http net/https openssl digest
		securerandom base64 tempfile tmpdir stringio strscan shellwords open3 benchmark bigdecimal forwardable delegate singleton
		timeout socket zlib pp prettyprint English etc fcntl io/console rbconfig yaml/store minitest minitest/autorun test/unit`)
)

// squash compara nombres sin separadores ni mayúsculas: «acme-lib», «AcmeLib» y «Acme::Lib» son lo mismo.
func squash(s string) string {
	return strings.ToLower(strings.NewReplacer("-", "", "_", "", ".", "", ":", "", "/", "", "\\", "").Replace(s))
}

// quoted son las apariciones de re sobre el texto original cuya primera palabra está en el código (no en un comentario ni en
// una cadena): el primer grupo es lo que va entre comillas, que en el texto enmascarado está en blanco.
func quoted(src, masked string, re *regexp.Regexp, fn func(value string, from, to int)) {
	for _, m := range re.FindAllStringSubmatchIndex(src, maxImportsRead) {
		at := m[0]
		for at < m[1] && (src[at] == ' ' || src[at] == '\t' || src[at] == '\n') {
			at++
		}
		if at < len(masked) && masked[at] == src[at] {
			fn(src[m[2]:m[3]], at, m[1])
		}
	}
}

func rubyOrigin(o *Origin, manifests []manifest, _ string) string {
	specs := slices.DeleteFunc(slices.Clone(manifests), func(m manifest) bool {
		return !strings.HasSuffix(m.Path, ".gemspec") || !ancestor(m.Path, o.Path)
	})
	spec, ok := nearest(o.Path, specs, func(m manifest) string { return m.Path })
	if !ok {
		return "No hay un .gemspec encima: otro proyecto no puede pedirlo como gema."
	}
	m := rbNameRE.FindStringSubmatch(spec.Src)
	if m == nil {
		return "Su .gemspec no dice el nombre de la gema como texto."
	}
	rel := relDir(path.Dir(spec.Path), o.Path)
	feature, inLib := strings.CutPrefix(rel, "lib/")
	if !inLib {
		return "No está en lib/: la gema no lo publica."
	}
	o.Package, o.Dist = m[1], m[1]
	o.Exact = []string{strings.TrimSuffix(feature, ".rb"), o.Dist, strings.ReplaceAll(o.Dist, "-", "/")}
	o.word = ""
	if o.scope != "" {
		o.word, _, _ = strings.Cut(o.scope, ".")
	}
	return ""
}

// rubyDecl es un manifiesto del consumidor.
type rubyDecl struct {
	path, own string
	gems      []string
}

func rubyDecls(manifests []manifest) []rubyDecl {
	var out []rubyDecl
	for _, m := range manifests {
		d := rubyDecl{path: m.Path}
		if n := rbNameRE.FindStringSubmatch(m.Src); n != nil && strings.HasSuffix(m.Path, ".gemspec") {
			d.own = n[1]
		}
		for _, g := range rbGemRE.FindAllStringSubmatch(m.Src, maxImportsRead) {
			d.gems = append(d.gems, g[1])
		}
		out = append(out, d)
	}
	return out
}

func rubyAnalyzer(ctx context.Context, s Search, o *Origin, p store.Project, manifests []manifest) (func(path, src string) (File, bool), error) {
	decls := rubyDecls(manifests)
	if slices.ContainsFunc(decls, func(d rubyDecl) bool { return d.own == o.Dist }) {
		return nil, nil
	}
	own, err := s.versions(ctx, `SELECT d.path, d.tx FROM symbol_def d
		JOIN path_current c ON c.project_id = d.project_id AND c.path = d.path AND c.tx = d.tx AND c.live
		WHERE d.project_id = $1 AND d.name_lower = lower($2) AND d.name = $2 AND d.lang = $3 AND d.scope = $4 LIMIT 1`, p.ID, o.Name, symbols.Ruby, o.scope)
	if err != nil {
		return nil, err
	}
	return func(file, src string) (File, bool) {
		f, ok := rubyUses(o, decls, file, src)
		if ok && len(own) > 0 {
			f.Certainty, f.Why = Maybe, append(f.Why, "este proyecto también define «"+o.Name+"» ahí")
		}
		return f, ok
	}, nil
}

func rubyUses(o *Origin, decls []rubyDecl, file, raw string) (File, bool) {
	if !strings.Contains(raw, o.Name) {
		return File{}, false
	}
	src, masked := maskedSource(file, raw)
	res := newFound(src)
	required := false
	at := lineCounter(src)
	quoted(src, masked, rbRequireRE, func(feature string, from, _ int) {
		if slices.Contains(o.Exact, feature) || strings.HasPrefix(feature, o.Exact[2]+"/") {
			required = true
			res.imported(at(from))
		}
	})
	declared := ""
	for _, d := range decls {
		if ancestor(d.path, file) && slices.Contains(d.gems, o.Dist) {
			declared = d.path
			break
		}
	}
	holder := strings.ReplaceAll(o.scope, ".", "::")
	// El módulo que lo contiene lleva el nombre de la gema.
	named := false
	for parts, i := strings.Split(o.scope, "."), 1; o.scope != "" && i <= len(parts); i++ {
		named = named || squash(strings.Join(parts[:i], "")) == squash(o.Dist)
	}
	member := o.Kind == symbols.KindMethod || o.Kind == symbols.KindFunc

	var exact []int
	switch {
	case holder == "":
		exact = loose(masked, o.Name, nil)
	default:
		exact = qualifiedBy(masked, holder, "::", o.Name, nil)
		if member {
			exact = append(exact, qualifiedBy(masked, holder, ".", o.Name, nil)...)
		}
	}
	switch {
	case len(exact) == 0:
	case required || named:
		res.sure = append(res.sure, exact...)
	default:
		res.doubt("no consta un `require` de la gema y el módulo no lleva su nombre")
		res.maybe = append(res.maybe, exact...)
	}
	if len(exact) == 0 && (required || holder != "" && strings.Contains(masked, holder)) {
		var lines []int
		if member {
			lines = members(masked, o.Name, nil)
		} else if holder != "" {
			lines = loose(masked, o.Name, nil)
		}
		if len(lines) > 0 {
			res.doubt("lo escribe sin el módulo delante: sin ejecutar no se sabe a qué se refiere")
			res.maybe = append(res.maybe, lines...)
		}
	}
	return res.file(o, declared)
}

// rubyExternal: un `require` ajeno no dice qué nombres trae, así que se ofrecen las constantes calificadas y lo que se les pide.
func rubyExternal(src, masked string, add func(string), _ func(string, string)) {
	foreign := strings.Contains(masked, "::")
	quoted(src, masked, rbRequireRE, func(feature string, _, _ int) {
		foreign = foreign || !rbStd[feature]
	})
	if !foreign {
		return
	}
	for _, c := range rbConstRE.FindAllString(masked, maxHits) {
		for name := range strings.SplitSeq(c, "::") {
			add(name)
		}
	}
	for _, m := range rbCallRE.FindAllStringSubmatch(masked, maxHits) {
		add(m[1])
	}
}
