package vcodigo

// Sugerencias para acotar una búsqueda con resultados: por lenguaje y por carpeta, contadas sobre lo hallado, cada una un
// enlace que añade el filtro a la consulta.

import (
	"cmp"
	"context"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/codesearch"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

const maxFacetItems = 6

// Facet es un grupo de sugerencias: «Lenguaje» o «Carpeta».
type Facet struct {
	Label string
	Items []FacetItem
}

// FacetItem es una sugerencia con en cuántos archivos de lo hallado está.
type FacetItem struct {
	Text  string
	Files string
	Href  string
}

// searchFacets propone acotar por lo que de verdad reparte: si todo lo hallado cae en el mismo grupo, o la consulta ya filtra
// por eso, no hay nada que proponer.
func (vm TextVM) SearchFacets(ctx context.Context, res []codesearch.FileResult) []Facet {
	if len(res) < 2 {
		return nil
	}
	_, filt := codesearch.ParseQuery(vm.Q)
	var out []Facet
	langKey, pathKey := textos.CodigoBuscaKeyLang.T(ctx), textos.CodigoBuscaKeyPath.T(ctx)
	add := func(label, filter string, of func(path string) string) {
		count := map[string]int{}
		for _, fr := range res {
			if key := of(fr.Path); key != "" {
				count[key]++
			}
		}
		keys := make([]string, 0, len(count))
		for k, n := range count {
			if n < len(res) && !strings.Contains(k, `"`) {
				keys = append(keys, k)
			}
		}
		slices.SortFunc(keys, func(a, b string) int { return cmp.Or(cmp.Compare(count[b], count[a]), strings.Compare(a, b)) })
		f := Facet{Label: label}
		for _, k := range keys[:min(len(keys), maxFacetItems)] {
			value := k
			if filter == pathKey {
				value += "**"
			}
			f.Items = append(f.Items, FacetItem{Text: k, Files: strconv.Itoa(count[k]), Href: vm.TextURL(vm.Q+" "+filter+QuoteFilter(value), 1)})
		}
		if len(f.Items) > 0 {
			out = append(out, f)
		}
	}
	if len(filt.Langs) == 0 {
		add("Lenguaje", langKey, codesearch.Language)
	}
	if len(filt.Paths) == 0 {
		add("Carpeta", pathKey, func(p string) string {
			dir, _, nested := strings.Cut(p, "/")
			if !nested {
				return ""
			}
			return dir + "/"
		})
	}
	return out
}

// quoteFilter entrecomilla el valor de un filtro que lleva espacios.
func QuoteFilter(v string) string {
	if strings.ContainsAny(v, " \t") {
		return `"` + v + `"`
	}
	return v
}

// onlyFileURL es la misma búsqueda solo en un archivo.
func (vm TextVM) OnlyFileURL(ctx context.Context, path string) string {
	if strings.ContainsAny(path, `"*?`) {
		return ""
	}
	return vm.TextURL(vm.Q+" "+textos.CodigoBuscaKeyFile.T(ctx)+QuoteFilter(path), 1)
}

// folderSearchHref abre la búsqueda de texto acotada a una carpeta, en el @N que se mira.
func folderSearchHref(base, dir string, ref vbase.RefInfo) string {
	v := url.Values{"modo": {"texto"}, "carpeta": {dir}}
	if !ref.AtTip {
		v.Set("en", vbase.At(ref.Tx))
	}
	return base + "/buscar?" + v.Encode()
}
