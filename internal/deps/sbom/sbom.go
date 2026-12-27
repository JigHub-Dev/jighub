// Package sbom escribe la lista de materiales de un proyecto en SPDX 2.3 y CycloneDX 1.5 (JSON). Es puro y
// determinista: el mismo Doc da los mismos bytes.
package sbom

import (
	"cmp"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"jighub/internal/deps/lockfile"
)

// Doc es lo que se describe: las dependencias de un proyecto en una transacción. Packages puede juntar varios archivos
// de bloqueo; los repetidos se unen.
type Doc struct {
	Project  string
	Tx       uint64
	Created  time.Time
	Packages []lockfile.Package
	Note     string // qué le falta a la lista; vacía, nada que se sepa
}

type component struct {
	lockfile.Package
	purl     string
	requires []int
}

type key struct{ ecosystem, name, version string }

// components une repetidos (directo si alguno lo es; de desarrollo si todos), ordena y resuelve Requires a índices.
func components(packages []lockfile.Package) []component {
	seen := make(map[key]int, len(packages))
	var list []component
	for _, p := range packages {
		k := key{p.Ecosystem, p.Name, p.Version}
		if i, ok := seen[k]; ok {
			c := &list[i]
			c.Direct = c.Direct || p.Direct
			c.Dev = c.Dev && p.Dev
			c.Requires = append(c.Requires, p.Requires...)
			c.License = cmp.Or(c.License, p.License)
			continue
		}
		seen[k] = len(list)
		p.Requires = slices.Clone(p.Requires) // no tocar lo del que llama
		list = append(list, component{Package: p})
	}
	slices.SortFunc(list, func(a, b component) int {
		return cmp.Or(strings.Compare(a.Ecosystem, b.Ecosystem), strings.Compare(a.Name, b.Name), strings.Compare(a.Version, b.Version))
	})
	for i, c := range list {
		seen[key{c.Ecosystem, c.Name, c.Version}] = i
	}
	used := make(map[string]int, len(list))
	for i := range list {
		c := &list[i]
		c.purl = purl(c.Package)
		if n := used[c.purl]; n > 0 { // ecosistemas desconocidos comparten "generic": la referencia debe ser única
			c.purl += "#" + strconv.Itoa(n)
		}
		used[purl(c.Package)]++
		for _, r := range c.Requires {
			at := strings.LastIndexByte(r, '@')
			if at <= 0 {
				continue
			}
			if to, ok := seen[key{c.Ecosystem, r[:at], r[at+1:]}]; ok && to != i {
				c.requires = append(c.requires, to)
			}
		}
		slices.Sort(c.requires)
		c.requires = slices.Compact(c.requires)
	}
	return list
}

// purlEscape codifica todo salvo lo que la especificación de purl deja tal cual.
func purlEscape(s string) string {
	var sb strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || strings.IndexByte(".-_~:", c) >= 0 {
			sb.WriteByte(c)
		} else {
			fmt.Fprintf(&sb, "%%%02X", c)
		}
	}
	return sb.String()
}

func purl(p lockfile.Package) string {
	kind, segments, version := "generic", []string{p.Name}, p.Version
	switch p.Ecosystem {
	case "npm":
		kind = "npm"
		if strings.HasPrefix(p.Name, "@") {
			segments = strings.SplitN(p.Name, "/", 2)
		}
	case "Go":
		kind, segments, version = "golang", strings.Split(p.Name, "/"), "v"+p.Version
	case "crates.io":
		kind = "cargo"
	case "PyPI":
		kind = "pypi"
	case "RubyGems":
		kind = "gem"
	case "Maven":
		kind, segments = "maven", strings.SplitN(p.Name, ":", 2)
	case "Packagist":
		kind, segments = "composer", strings.SplitN(p.Name, "/", 2)
	case "NuGet":
		kind = "nuget"
	}
	for i, s := range segments {
		segments[i] = purlEscape(s)
	}
	return "pkg:" + kind + "/" + strings.Join(segments, "/") + "@" + purlEscape(version)
}

// documentID es un UUID (versión 8) sacado del contenido, para no depender del azar.
func documentID(format string, d Doc, list []component) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00%d\x00%d\x00", format, d.Project, d.Tx, d.Created.Unix())
	for _, c := range list {
		fmt.Fprintf(h, "%s\x00%t%t%v\x00", c.purl, c.Direct, c.Dev, c.requires)
		if c.License != "" {
			fmt.Fprintf(h, "%s\x00", c.License)
		}
	}
	if d.Note != "" {
		fmt.Fprintf(h, "%s\x00", d.Note)
	}
	s := h.Sum(nil)[:16]
	s[6] = s[6]&0x0f | 0x80
	s[8] = s[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", s[0:4], s[4:6], s[6:8], s[8:10], s[10:16])
}

func timestamp(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05Z") }

func encode(w io.Writer, v any) error {
	e := json.NewEncoder(w)
	e.SetIndent("", "  ")
	e.SetEscapeHTML(false)
	return e.Encode(v)
}

type spdxDocument struct {
	SPDXVersion   string             `json:"spdxVersion"`
	DataLicense   string             `json:"dataLicense"`
	SPDXID        string             `json:"SPDXID"`
	Name          string             `json:"name"`
	Namespace     string             `json:"documentNamespace"`
	CreationInfo  spdxCreation       `json:"creationInfo"`
	Packages      []spdxPackage      `json:"packages"`
	Relationships []spdxRelationship `json:"relationships"`
}

type spdxCreation struct {
	Created  string   `json:"created"`
	Creators []string `json:"creators"`
	Comment  string   `json:"comment,omitempty"`
}

type spdxPackage struct {
	Name             string    `json:"name"`
	SPDXID           string    `json:"SPDXID"`
	Version          string    `json:"versionInfo"`
	DownloadLocation string    `json:"downloadLocation"`
	FilesAnalyzed    bool      `json:"filesAnalyzed"`
	LicenseConcluded string    `json:"licenseConcluded"`
	LicenseDeclared  string    `json:"licenseDeclared"`
	LicenseComments  string    `json:"licenseComments,omitempty"`
	Copyright        string    `json:"copyrightText"`
	ExternalRefs     []spdxRef `json:"externalRefs,omitempty"`
}

type spdxRef struct {
	Category string `json:"referenceCategory"`
	Type     string `json:"referenceType"`
	Locator  string `json:"referenceLocator"`
}

type spdxRelationship struct {
	Element string `json:"spdxElementId"`
	Type    string `json:"relationshipType"`
	Related string `json:"relatedSpdxElement"`
}

func spdxPkg(name, id, version string) spdxPackage {
	const unknown = "NOASSERTION"
	return spdxPackage{Name: name, SPDXID: id, Version: version, DownloadLocation: unknown,
		LicenseConcluded: unknown, LicenseDeclared: unknown, Copyright: unknown}
}

// SPDX escribe el documento en SPDX 2.3 JSON.
func SPDX(w io.Writer, d Doc) error {
	list := components(d.Packages)
	const root = "SPDXRef-Project"
	at := "@" + strconv.FormatUint(d.Tx, 10)
	doc := spdxDocument{
		SPDXVersion:   "SPDX-2.3",
		DataLicense:   "CC0-1.0",
		SPDXID:        "SPDXRef-DOCUMENT",
		Name:          d.Project + at,
		Namespace:     "urn:uuid:" + documentID("spdx", d, list),
		CreationInfo:  spdxCreation{Created: timestamp(d.Created), Creators: []string{"Tool: jighub"}, Comment: d.Note},
		Packages:      []spdxPackage{spdxPkg(d.Project, root, at)},
		Relationships: []spdxRelationship{{"SPDXRef-DOCUMENT", "DESCRIBES", root}},
	}
	id := func(i int) string { return "SPDXRef-Package-" + strconv.Itoa(i+1) }
	for i, c := range list {
		p := spdxPkg(c.Name, id(i), c.Version)
		switch {
		case spdxExpression(c.License):
			p.LicenseDeclared = c.License
		case c.License != "":
			p.LicenseComments = "El archivo de bloqueo dice: " + c.License // idioma: no
		}
		ref, _, _ := strings.Cut(c.purl, "#")
		p.ExternalRefs = []spdxRef{{"PACKAGE-MANAGER", "purl", ref}}
		doc.Packages = append(doc.Packages, p)
		switch {
		case c.Direct && c.Dev:
			doc.Relationships = append(doc.Relationships, spdxRelationship{id(i), "DEV_DEPENDENCY_OF", root})
		case c.Direct:
			doc.Relationships = append(doc.Relationships, spdxRelationship{root, "DEPENDS_ON", id(i)})
		}
		for _, to := range c.requires {
			doc.Relationships = append(doc.Relationships, spdxRelationship{id(i), "DEPENDS_ON", id(to)})
		}
	}
	return encode(w, doc)
}

type cdxDocument struct {
	Format       string          `json:"bomFormat"`
	SpecVersion  string          `json:"specVersion"`
	Serial       string          `json:"serialNumber"`
	Version      int             `json:"version"`
	Metadata     cdxMetadata     `json:"metadata"`
	Components   []cdxComponent  `json:"components"`
	Dependencies []cdxDependency `json:"dependencies"`
}

type cdxMetadata struct {
	Timestamp  string        `json:"timestamp"`
	Tools      cdxTools      `json:"tools"`
	Component  cdxComponent  `json:"component"`
	Properties []cdxProperty `json:"properties,omitempty"`
}

type cdxProperty struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type cdxTools struct {
	Components []cdxComponent `json:"components"`
}

type cdxComponent struct {
	Type    string `json:"type"`
	Ref     string `json:"bom-ref,omitempty"`
	Group   string `json:"group,omitempty"`
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
	Scope   string `json:"scope,omitempty"`
	PURL    string `json:"purl,omitempty"`
	// Licenses es la que escribe el archivo de bloqueo: identificador SPDX, expresión o, si no es ninguna, su nombre.
	Licenses []cdxLicense `json:"licenses,omitempty"`
}

type cdxLicense struct {
	License    *cdxLicenseID `json:"license,omitempty"`
	Expression string        `json:"expression,omitempty"`
}

type cdxLicenseID struct {
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
}

type cdxDependency struct {
	Ref       string   `json:"ref"`
	DependsOn []string `json:"dependsOn,omitempty"`
}

// CycloneDX escribe el documento en CycloneDX 1.5 JSON. Lo de desarrollo va con scope "excluded".
func CycloneDX(w io.Writer, d Doc) error {
	list := components(d.Packages)
	const root = "project"
	doc := cdxDocument{
		Format:      "CycloneDX",
		SpecVersion: "1.5",
		Serial:      "urn:uuid:" + documentID("cyclonedx", d, list),
		Version:     1,
		Metadata: cdxMetadata{
			Timestamp: timestamp(d.Created),
			Tools:     cdxTools{Components: []cdxComponent{{Type: "application", Name: "jighub"}}},
			Component: cdxComponent{Type: "application", Ref: root, Name: d.Project, Version: "@" + strconv.FormatUint(d.Tx, 10)},
		},
		Components: []cdxComponent{},
	}
	if d.Note != "" {
		doc.Metadata.Properties = []cdxProperty{{Name: "jighub:note", Value: d.Note}}
	}
	var direct []string
	deps := []cdxDependency{}
	for _, c := range list {
		comp := cdxComponent{Type: "library", Ref: c.purl, Name: c.Name, Version: c.Version, Scope: "required"}
		comp.PURL, _, _ = strings.Cut(c.purl, "#")
		comp.Licenses = cdxLicenses(c.License)
		if c.Dev {
			comp.Scope = "excluded"
		}
		switch {
		case c.Ecosystem == "Maven":
			if group, name, ok := strings.Cut(c.Name, ":"); ok {
				comp.Group, comp.Name = group, name
			}
		case c.Ecosystem == "npm" && strings.HasPrefix(c.Name, "@"):
			if group, name, ok := strings.Cut(c.Name, "/"); ok {
				comp.Group, comp.Name = group, name
			}
		}
		doc.Components = append(doc.Components, comp)
		if c.Direct {
			direct = append(direct, c.purl)
		}
		dep := cdxDependency{Ref: c.purl}
		for _, to := range c.requires {
			dep.DependsOn = append(dep.DependsOn, list[to].purl)
		}
		deps = append(deps, dep)
	}
	doc.Dependencies = append([]cdxDependency{{Ref: root, DependsOn: direct}}, deps...)
	return encode(w, doc)
}
