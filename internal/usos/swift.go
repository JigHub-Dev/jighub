package usos

// Swift. Se publica por módulos (un target en Sources/<Nombre>): quien lo usa hace `import Nombre`. Un nombre suelto solo es
// seguro si ese es el único módulo ajeno que el archivo importa, o si se importa o escribe calificado. La dependencia se busca
// en Package.swift.

import (
	"context"
	"path"
	"regexp"
	"slices"
	"strings"

	"jighub/internal/store"
	"jighub/internal/symbols"
)

const famSwift = "swift"

var swiftFamily = family{
	langs:     []string{symbols.Swift},
	manifests: []string{"package.swift"},
	mayImport: []string{"import "},
	origin:    swiftOrigin,
	analyzer:  swiftAnalyzer,
	external:  swiftExternal,
	brought:   func(string, string, func(string, int, int)) {},
	public:    func(file, _, _ string) bool { return !strings.Contains("/"+file, "/Tests/") },
}

var (
	swImportRE  = regexp.MustCompile(`(?m)^[ \t]*(?:@\w+[ \t]+)*import[ \t]+(?:(class|struct|enum|protocol|func|typealias|var|let|actor)[ \t]+)?([A-Za-z_]\w*)(?:\.([A-Za-z_]\w*))?`)
	swPackageRE = regexp.MustCompile(`\bPackage\s*\(\s*name\s*:\s*"([^"]+)"`)
	swProductRE = regexp.MustCompile(`\.(?:product|byName|target)\s*\(\s*name\s*:\s*"([^"]+)"`)
	swDepListRE = regexp.MustCompile(`\bdependencies\s*:\s*\[([^\[\]]*)\]`)
	swStringRE  = regexp.MustCompile(`"([^"\n]*)"`)
	swURLRE     = regexp.MustCompile(`\.package\s*\([^)]*?(?:url|path)\s*:\s*"([^"]+)"`)
	swTypeRE    = regexp.MustCompile(`\b([A-Z]\w*)\b`)
	swCallRE    = regexp.MustCompile(`\.([a-z_]\w*)\s*\(`)
	swApple     = words(`Swift Foundation SwiftUI UIKit AppKit Combine XCTest Testing Dispatch CoreData CoreGraphics CoreFoundation
		CoreLocation MapKit AVFoundation Darwin Glibc FoundationNetworking os OSLog Observation SwiftData WidgetKit StoreKit
		CloudKit Network Security Metal QuartzCore PhotosUI WebKit UserNotifications`)
)

type swImport struct {
	module, name, kind string
	from, to           int
}

func swImports(masked string) []swImport {
	var out []swImport
	for _, m := range swImportRE.FindAllStringSubmatchIndex(masked, maxImportsRead) {
		g := func(n int) string {
			if m[2*n] < 0 {
				return ""
			}
			return masked[m[2*n]:m[2*n+1]]
		}
		out = append(out, swImport{kind: g(1), module: g(2), name: g(3), from: m[0], to: m[1]})
	}
	return out
}

func swiftOrigin(o *Origin, manifests []manifest, _ string) string {
	words := sigWords(o.sig)
	public := slices.Contains(words, "public") || slices.Contains(words, "open")
	switch {
	case strings.Contains("/"+o.Path, "/Tests/"):
		return "Está en las pruebas: no se publica."
	case slices.Contains(words, "private") || slices.Contains(words, "fileprivate"):
		return "Es privado: nada fuera de su archivo puede usarlo."
	case slices.Contains(words, "internal"):
		return "Es `internal`: solo se ve dentro de su módulo."
	case !public && o.scope == "":
		return "No es `public`: sin decirlo, Swift no lo deja usar fuera de su módulo."
	case !public:
		o.Doubt = append(o.Doubt, "no consta que sea `public`")
	}
	var specs []manifest
	for _, m := range manifests {
		if ancestor(m.Path, o.Path) {
			specs = append(specs, m)
		}
	}
	spec, ok := nearest(o.Path, specs, func(m manifest) string { return m.Path })
	if !ok {
		return "No hay un Package.swift encima: otro proyecto no puede pedirlo."
	}
	if n := swPackageRE.FindStringSubmatch(spec.Src); n != nil {
		o.Dist = strings.ToLower(n[1])
		o.Package = n[1]
	}
	parts := strings.Split(o.Path, "/")
	if i := slices.Index(parts, "Sources"); i >= 0 && i+2 < len(parts) {
		o.Package = parts[i+1]
	}
	if o.Package == "" {
		return "No se sabe en qué módulo está."
	}
	o.Exact, o.word = []string{o.Package}, o.Package
	return ""
}

// swRequires dice si un Package.swift pide el módulo (o el paquete que lo publica).
func swRequires(src, module, dist string) bool {
	for _, m := range swProductRE.FindAllStringSubmatch(src, 200) {
		if m[1] == module {
			return true
		}
	}
	for _, m := range swDepListRE.FindAllStringSubmatch(src, 200) {
		for _, s := range swStringRE.FindAllStringSubmatch(m[1], 200) {
			if s[1] == module {
				return true
			}
		}
	}
	for _, m := range swURLRE.FindAllStringSubmatch(src, 200) {
		if dist != "" && strings.ToLower(strings.TrimSuffix(path.Base(m[1]), ".git")) == dist {
			return true
		}
	}
	return false
}

func swiftAnalyzer(ctx context.Context, s Search, o *Origin, p store.Project, manifests []manifest) (func(path, src string) (File, bool), error) {
	own, err := s.versions(ctx, `SELECT path, tx FROM path_current WHERE project_id = $1 AND live AND strpos('/' || path, $2) > 0 LIMIT 1`,
		p.ID, "/Sources/"+o.Package+"/")
	if err != nil || len(own) > 0 {
		return nil, err
	}
	return func(file, src string) (File, bool) { return swiftUses(o, manifests, file, src) }, nil
}

func swiftUses(o *Origin, manifests []manifest, file, raw string) (File, bool) {
	if !strings.Contains(raw, o.Name) {
		return File{}, false
	}
	src, masked := maskedSource(file, raw)
	res := newFound(src)
	imports := swImports(masked)
	var spans [][2]int
	via, explicit, others := 0, false, 0
	at := lineCounter(masked)
	for _, im := range imports {
		spans = append(spans, [2]int{im.from, im.to})
		switch {
		case im.module == o.Package:
			via = at(im.from)
			explicit = explicit || im.name == o.Name
		case !swApple[im.module]:
			others++
		}
	}
	if via == 0 {
		return File{}, false
	}
	res.imported(via)
	holder := o.scope[strings.LastIndexByte(o.scope, '.')+1:]
	// `Modulo.Nombre` escrito entero.
	var lines []int
	if holder == "" {
		res.sure = append(res.sure, qualifiedBy(masked, o.Package, ".", o.Name, spans)...)
		lines = loose(masked, o.Name, spans)
		if explicit && len(lines) == 0 {
			lines = []int{via}
		}
	} else {
		lines = qualifiedBy(masked, holder, ".", o.Name, spans)
	}
	switch {
	case len(lines) == 0:
	case explicit || others == 0:
		res.sure = append(res.sure, lines...)
	default:
		res.doubt("importa también otros módulos: el nombre puede ser de otro")
		res.maybe = append(res.maybe, lines...)
	}
	if holder != "" && len(lines) == 0 {
		if m := members(masked, o.Name, spans); len(m) > 0 {
			res.doubt("es un miembro: sin analizar tipos no se sabe sobre qué valor se usa")
			res.maybe = append(res.maybe, m...)
		}
	}
	declared := ""
	for _, m := range manifests {
		if ancestor(m.Path, file) && swRequires(m.Src, o.Package, o.Dist) {
			declared = m.Path
			break
		}
	}
	return res.file(o, declared)
}

func swiftExternal(_, masked string, add func(string), _ func(string, string)) {
	imports := swImports(masked)
	if !slices.ContainsFunc(imports, func(i swImport) bool { return !swApple[i.module] }) {
		return
	}
	for _, re := range []*regexp.Regexp{swTypeRE, swCallRE} {
		for _, m := range re.FindAllStringSubmatch(masked, maxHits) {
			add(m[1])
		}
	}
}
