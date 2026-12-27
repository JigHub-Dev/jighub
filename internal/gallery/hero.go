package gallery

import (
	"context"
	"errors"
	"net/url"
	"path"
	"strings"
	"unicode"

	"golang.org/x/net/html"

	"jighub/internal/card"
	"jighub/internal/imaging"
	"jighub/internal/pintor"
)

// La portada del README, la que sale al compartir el proyecto cuando nadie subió una imagen: un archivo del propio tronco que va
// antes del primer párrafo de texto, ancho y apaisado. Más estricta que la imagen de la galería (FromReadme): aquí la imagen
// ocupa sola la tarjeta.

const (
	// minHeroW es el ancho mínimo de una portada.
	minHeroW = 600
	// maxHeroTries es cuántas imágenes de la cabecera se miran como mucho: un logotipo pequeño puede ir delante de la portada.
	maxHeroTries = 3
)

// Lead es una imagen de la cabecera del README: su ruta en el repositorio y su texto alternativo.
type Lead struct{ Path, Alt string }

// Leads da las imágenes del repositorio que van antes del primer texto de un README de la raíz. Quedan fuera las de otros
// sitios, las insignias, los SVG y los GIF.
func Leads(ctx context.Context, src []byte) ([]Lead, error) {
	read, err := pintor.Do(ctx, "gallery.readme", src, "", func() (readmeText, error) { return readReadme(src), nil })
	if errors.Is(err, pintor.ErrNotPainted) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Lead
	for _, ref := range read.Lead {
		if (ref.Width > 0 && ref.Width < 200) || (ref.Height > 0 && ref.Height < 100) {
			continue
		}
		u, err := url.Parse(ref.Src)
		if err != nil || u.Scheme != "" || u.Host != "" || strings.Contains(u.Fragment, "gh-dark-mode-only") {
			continue
		}
		name := repoPath("", u.Path)
		switch strings.ToLower(path.Ext(name)) {
		case ".png", ".jpg", ".jpeg", ".webp":
		default:
			continue
		}
		if badgeName.MatchString(name) || iconName.MatchString(path.Base(name)) {
			continue
		}
		if out = append(out, Lead{Path: name, Alt: cleanText(ref.Alt)}); len(out) == maxHeroTries {
			break
		}
	}
	return out, nil
}

// leading son las imágenes que aparecen antes del primer texto; los títulos no cuentan como texto.
func leading(nodes []*html.Node) []imgRef {
	var out []imgRef
	var walk func(n *html.Node, heading bool) bool // false: ya empezó el texto
	walk = func(n *html.Node, heading bool) bool {
		switch {
		case n.Type == html.TextNode:
			return heading || !strings.ContainsFunc(n.Data, unicode.IsLetter)
		case n.Type != html.ElementNode:
			return true
		}
		switch n.Data {
		case "pre", "code", "script", "style":
			return true
		case "img":
			images(n, &out)
			return true
		case "h1", "h2", "h3", "h4", "h5", "h6", "figcaption":
			heading = true
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if !walk(c, heading) {
				return false
			}
		}
		return true
	}
	for _, n := range nodes {
		if !walk(n, false) {
			break
		}
	}
	return out
}

// HeroFits dice si el archivo sirve de portada: PNG, JPG o WebP (lo decide el contenido), de 600 px de ancho o más y entre
// 1,3 y 3,2 veces más ancho que alto. Solo lee la cabecera.
func HeroFits(data []byte) bool {
	h, err := imaging.Inspect(data, imaging.Limits{MaxSide: maxSide, MaxPixels: maxPixels, Output: card.W * card.H, WebPGIF: true})
	if err != nil || h.Format == imaging.GIF {
		return false
	}
	w, ht := h.Width, h.Height
	if h.Orientation >= 5 {
		w, ht = ht, w
	}
	return w >= minHeroW && 10*w >= 13*ht && 10*w <= 32*ht
}
