package web

// Las imágenes de un README ya pintado: con el hueco que van a ocupar, para que la página no salte, y sin retrasar las de
// arriba. Las medidas salen de la cabecera del propio archivo y se guardan por su contenido en la memoria con tope del
// proceso. Lo que no se puede saber (una imagen de fuera, rota, un SVG sin medidas) queda como lo pintó md.

import (
	"context"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"

	nethtml "golang.org/x/net/html"

	"jighub/internal/imaging"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vcodigo"
)

const (
	maxSizedImages = 100 // archivos distintos que se miran por documento
	maxEagerImages = 6   // las del primer bloque con imágenes: una fila de insignias o un logo y su captura
	// Sin medidas del autor, más pequeña o más alargada que esto ya la trata readme.css (min-width y min-height de 1.25em) y
	// con medidas se vería distinta.
	minSizedSide  = 40
	maxSizedRatio = 15
	heroHeight    = 112 // el tope de alto de .jh-hero en readme.css
)

// sizedPercents son los anchos en porcentaje que readme.css sabe repetir con una clase.
var sizedPercents = []string{"25", "30", "33", "40", "45", "48", "49", "50", "60", "70", "75", "80", "90", "100"}

type imageDims struct{ W, H int }

type unsizedKey struct{}

// withoutImageSizes es para quien enseña un README con otra hoja de estilos (los diseños de perfil): con sus reglas, unas
// medidas puestas aquí podrían deformar la imagen.
func withoutImageSizes(ctx context.Context) context.Context {
	return context.WithValue(ctx, unsizedKey{}, true)
}

func unsized(ctx context.Context) bool { return ctx.Value(unsizedKey{}) != nil }

// sizedReadme completa las imágenes de un README recién pintado, antes de guardarlo. Si jig no contestó por alguna, sale
// como estaba y no se guarda.
func (s *Server) sizedReadme(ctx context.Context, p store.Project, tx uint64, rawBase string, o readmeOut) readmeOut {
	if o.Text {
		return o
	}
	var complete bool
	o.HTML, complete = s.sizeImages(ctx, p, tx, rawBase, o.HTML)
	o.Partial = o.Partial || !complete
	return o
}

// sizeImages reescribe las <img> de doc: las del primer bloque sin loading="lazy", y las del proyecto (bajo rawBase) con sus
// medidas. Las que ya las traen mandan; el resto de doc sale byte a byte. complete es false si faltó preguntar algo.
func (s *Server) sizeImages(ctx context.Context, p store.Project, tx uint64, rawBase, doc string) (out string, complete bool) {
	complete = true
	if !strings.Contains(doc, "<img") {
		return doc, true
	}
	seen := map[string]imageDims{}
	dims := func(u string) imageDims {
		u, _, _ = strings.Cut(u, "#") // «#gh-dark-mode-only»
		rel, own := strings.CutPrefix(u, rawBase+"/")
		if !own || unsized(ctx) {
			return imageDims{}
		}
		rel, err := url.PathUnescape(rel)
		if err != nil {
			return imageDims{}
		}
		if rel, err = cleanPath(rel); err != nil || rel == "" {
			return imageDims{}
		}
		d, done := seen[rel]
		if !done && len(seen) < maxSizedImages {
			if d, err = s.imageDims(ctx, p, tx, rel); err != nil {
				complete = false
			}
			seen[rel] = d
		}
		return d
	}

	type box struct {
		name    string
		classes []string
	}
	var (
		b         strings.Builder
		boxes     []box
		sources   []string // las direcciones de los <source> del <picture> abierto
		inPicture bool
		images    int
		below     bool // ya se cerró el bloque de la primera imagen
	)
	inside := func(class string) bool {
		return slices.ContainsFunc(boxes, func(x box) bool { return slices.Contains(x.classes, class) })
	}
	z := nethtml.NewTokenizer(strings.NewReader(doc))
	for {
		tt := z.Next()
		raw := string(z.Raw()) // antes de leer nombres y atributos, que el tokenizador cambia en su sitio
		if tt == nethtml.ErrorToken {
			b.WriteString(raw)
			return b.String(), complete
		}
		if tt == nethtml.StartTagToken || tt == nethtml.SelfClosingTagToken || tt == nethtml.EndTagToken {
			tag, more := z.TagName()
			name := string(tag)
			attrs := map[string]string{}
			for more {
				var k, v []byte
				k, v, more = z.TagAttr()
				attrs[string(k)] = string(v)
			}
			end := tt == nethtml.EndTagToken
			switch name {
			case "picture":
				inPicture, sources = !end, nil
			case "source":
				if inPicture {
					for c := range strings.SplitSeq(attrs["srcset"]+","+attrs["src"], ",") {
						if f := strings.Fields(c); len(f) > 0 {
							sources = append(sources, f[0])
						}
					}
				}
			case "img":
				if end {
					break
				}
				images++
				if !below && images <= maxEagerImages {
					raw = strings.Replace(raw, ` loading="lazy"`, "", 1)
				}
				d := dims(attrs["src"])
				// El navegador da las medidas de la <img> a la fuente que elija: solo valen si todas miden lo mismo.
				fits := d.W > 0 && !slices.ContainsFunc(sources, func(u string) bool { return dims(u) != d })
				// El icono de un botón sin medidas lo estira readme.css a 1.25em, y con ellas quedaría más pequeño.
				if fits && (attrs["width"] != "" || !inside("jh-buttons")) {
					raw = sizedTag(raw, attrs, d, inside("jh-hero"))
				}
				sources = nil
			case "div", "p", "section":
				if !end {
					boxes = append(boxes, box{name, strings.Fields(attrs["class"])})
				} else {
					for i := len(boxes) - 1; i >= 0; i-- {
						if boxes[i].name == name {
							boxes = boxes[:i]
							break
						}
					}
				}
			}
			if end && images > 0 {
				switch name {
				case "p", "div", "section", "li", "tr", "table", "figure", "details", "blockquote", "h2", "h3", "h4", "h5", "h6":
					below = true
				}
			}
		}
		b.WriteString(raw)
	}
}

// sizedTag añade a una <img> las medidas que le faltan para reservar su hueco, sin cambiar cómo se ve: la hoja de estilos ya
// pone height:auto a la que declara su ancho.
func sizedTag(raw string, attrs map[string]string, d imageDims, hero bool) string {
	if attrs["height"] != "" {
		return raw // el alto del autor ya guarda el sitio
	}
	var add string
	width := attrs["width"]
	switch pct, percent := strings.CutSuffix(width, "%"); {
	case width == "":
		if d.W < minSizedSide || d.H < minSizedSide || d.W > maxSizedRatio*d.H {
			return raw
		}
		if hero && d.H > heroHeight {
			if d = (imageDims{(d.W*heroHeight + d.H/2) / d.H, heroHeight}); d.W < minSizedSide {
				return raw
			}
		}
		add = ` width="` + strconv.Itoa(d.W) + `" height="` + strconv.Itoa(d.H) + `"`
	case percent:
		// Un porcentaje en el atributo no da proporción: el ancho pasa a una clase y quedan las medidas del archivo.
		old := ` width="` + width + `"`
		if !slices.Contains(sizedPercents, pct) || !strings.Contains(raw, old) {
			return raw
		}
		raw = strings.Replace(raw, old, "", 1)
		add = ` width="` + strconv.Itoa(d.W) + `" height="` + strconv.Itoa(d.H) + `" class="md-ancho-` + pct + `"`
	default:
		n, err := strconv.Atoi(width)
		if err != nil || n <= 0 {
			return raw
		}
		h := (n*d.H + d.W/2) / d.W
		if h < 1 {
			return raw
		}
		add = ` height="` + strconv.Itoa(h) + `"`
	}
	at := len(raw) - 1
	if strings.HasSuffix(raw, "/>") {
		at--
	}
	return raw[:at] + add + raw[at:]
}

// imageDims son las medidas con que se enseña una imagen del proyecto; en cero, si no se pueden saber. El archivo se lee una
// vez por contenido, con la clave del proyecto y de lo que puede leer quien mira (llave).
func (s *Server) imageDims(ctx context.Context, p store.Project, tx uint64, rel string) (imageDims, error) {
	ext := strings.ToLower(path.Ext(rel))
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg":
	default:
		return imageDims{}, nil
	}
	info, err := s.catMemo(ctx, p, tx, rel)
	if jigd.IsNotFound(err) || jigd.IsUnsupportedFile(err) {
		return imageDims{}, nil
	}
	if err != nil || info.Kind != "file" || info.Target != "" || info.Hash == "" {
		return imageDims{}, err
	}
	return memo(s.cache, "medida-img:"+s.llave(ctx, p)+":"+ext+":"+info.Hash, forever, func() (imageDims, error) {
		head, _, err := s.jd.ReadHead(ctx, p.JigdProject, tx, rel, vcodigo.ImageHeadBytes)
		if jigd.IsUnsupportedFile(err) { // repetirlo no lo arregla: se recuerda como sin medidas
			return imageDims{}, nil
		}
		if err != nil {
			return imageDims{}, err
		}
		var d imageDims
		if ext == ".svg" {
			d.W, d.H = svgOwnSize(head, info.Size)
		} else {
			d.W, d.H = imaging.ShownSize(head, info.Size)
		}
		if d.W <= 0 || d.H <= 0 || d.W > 1<<16 || d.H > 1<<16 {
			d = imageDims{}
		}
		return d, nil
	})
}
