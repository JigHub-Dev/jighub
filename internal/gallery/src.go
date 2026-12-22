// Package gallery es la capa de datos de la galería del inicio: lo que la tarjeta de un proyecto enseña (frase, imagen,
// cuándo cambió y su puesto, tabla project_gallery), la portada que sube quien mantiene y la portada que se genera cuando no
// hay ninguna. Qué proyectos salen y en qué orden lo decide la página (community.Gallery).
package gallery

import "strings"

// CoverPath es el último tramo de la ruta que sirve la portada de un proyecto: GET /{org}/{proj}/portada.
const CoverPath = "/portada"

// ImageSrc dice la dirección de la imagen de la tarjeta, o «» si toca la portada generada. Orden: 1) la subida en los
// ajustes, 2) la primera imagen del README, 3) la generada.
//
//	base          «/org/proj»
//	coverVersion  project_covers.version; «» si no subieron ninguna
//	image         project_gallery.image: URL https o ruta del repositorio; «» si no hay
//	proxy         imgproxy.Proxy.URL: las imágenes de fuera siempre pasan por él
func ImageSrc(base, coverVersion, image string, proxy func(string) string) string {
	switch {
	case coverVersion != "":
		return base + CoverPath + "?v=" + coverVersion
	case image == "":
		return ""
	case strings.HasPrefix(image, "https://"):
		if proxy == nil {
			return ""
		}
		return proxy(image)
	}
	return base + CoverPath
}
