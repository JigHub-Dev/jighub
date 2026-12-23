package web

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"path"
	"strconv"
	"strings"

	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// Comparar imágenes (docs/diseno/COMPARAR-IMAGENES.md): diff.json?imagen=1 dice cómo son las dos versiones de una imagen de un
// cambio. La imagen en sí la pide el navegador a /crudo, con sus permisos, sus cabeceras y sus topes.

// maxImagePixels acota lo que se manda pintar: un PNG de pocos megas puede descomprimirse en gigas en la pestaña.
const maxImagePixels = 40_000_000

// imageSide es una versión de la imagen.
type imageSide struct {
	Src      string `json:"src,omitempty"` // vacío: no se carga, y Note dice por qué
	Download string `json:"download"`
	Bytes    int64  `json:"bytes"`
	Size     string `json:"size"`
	Width    int    `json:"width,omitempty"` // 0: lo mide el navegador
	Height   int    `json:"height,omitempty"`
	Note     string `json:"note,omitempty"`
	hash     string
	shown    bool
}

type imagePair struct {
	Before *imageSide `json:"before,omitempty"` // nil: la imagen es nueva
	After  *imageSide `json:"after,omitempty"`  // nil: se eliminó
	Delta  string     `json:"delta,omitempty"`  // cuánto creció o menguó
	Same   bool       `json:"same,omitempty"`   // mismo contenido byte a byte
	Why    string     `json:"why,omitempty"`    // no hay comparación, y por qué
}

// setDelta dice cuánto creció o menguó y si las dos versiones son la misma.
func (out *imagePair) setDelta() {
	x, y := out.Before, out.After
	if x == nil || y == nil {
		return
	}
	out.Same = x.hash != "" && x.hash == y.hash
	switch d := y.Bytes - x.Bytes; {
	case d > 0:
		out.Delta = "+" + vbase.HumanSize(d)
	case d < 0:
		out.Delta = "−" + vbase.HumanSize(-d)
	}
}

// imageFormat dice si el contenido es una imagen que el navegador sepa pintar, según su extensión y sus primeros bytes. raster
// es false en SVG, que no tiene píxeles que descomprimir. Las medidas son 0 si no se leen de la cabecera.
func imageFormat(ext string, head []byte) (w, h int, raster, ok bool) {
	if ext == ".svg" {
		_, w, h, ok = svgSize(head)
		return w, h, false, ok
	}
	if imageExt[ext] == "" {
		return 0, 0, false, false
	}
	if cfg, _, err := imageSize(head); err == nil && cfg.Width > 0 && cfg.Height > 0 {
		return cfg.Width, cfg.Height, true, true
	}
	// Los que jighub no sabe medir (y un JPEG con una cabecera larguísima) se reconocen por su firma.
	switch {
	case bytes.HasPrefix(head, []byte("\xff\xd8\xff")), bytes.HasPrefix(head, []byte("BM")), bytes.HasPrefix(head, []byte("\x00\x00\x01\x00")):
		return 0, 0, true, true
	case len(head) >= 12 && (string(head[4:12]) == "ftypavif" || string(head[4:12]) == "ftypavis"):
		return 0, 0, true, true
	}
	return 0, 0, false, false
}

// describeImage decide qué se enseña de una versión: la imagen o por qué no.
func describeImage(rel string, head []byte, info jigd.CatInfo) imageSide {
	side := imageSide{Bytes: info.Size, Size: vbase.HumanSize(info.Size), hash: info.Hash}
	if info.Size > vbase.MaxImageBytes {
		side.Note = "Pesa " + side.Size + ": pasa del tope de " + vbase.HumanSize(vbase.MaxImageBytes) + " y no se carga aquí."
		return side
	}
	w, h, raster, ok := imageFormat(strings.ToLower(path.Ext(rel)), head)
	side.Width, side.Height = w, h
	switch {
	case !ok:
		side.Note = "El contenido no es una imagen que el navegador sepa mostrar. No se carga."
	case raster && int64(w)*int64(h) > maxImagePixels:
		side.Note = "Mide " + vbase.Thousands(w) + " × " + vbase.Thousands(h) + " px: es demasiado grande para mostrarla aquí."
	default:
		side.shown = true
	}
	return side
}

// imageSideOf mira la versión de rel en @tx; nil si allí no está. @0 es el árbol vacío (para jig, tx 0 sería la punta).
func (s *Server) imageSideOf(ctx context.Context, ref vbase.ProjectRef, tx uint64, rel string) (*imageSide, error) {
	if tx == 0 {
		return nil, nil
	}
	p := ref.Project
	side, err := memo(s.cache, "img:"+s.ambito(ctx, p)+":"+strconv.FormatUint(tx, 10)+":"+rel, forever, func() (imageSide, error) {
		head, info, err := s.jd.ReadHead(ctx, p.JigdProject, tx, rel, vcodigo.ImageHeadBytes)
		if info.Kind != "" && info.Kind != "file" {
			return imageSide{Size: vbase.HumanSize(info.Size), Bytes: info.Size, Note: "No es un archivo, así que no hay imagen que mostrar."}, nil
		}
		if err != nil {
			return imageSide{}, err
		}
		return describeImage(rel, head, info), nil
	})
	if jigd.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	raw := vbase.CodeLinks{Base: ref.Base(), Trunk: ref.Trunk, Tx: tx}.Raw(rel)
	side.Download = raw + "?descargar=1"
	if side.shown {
		side.Src = raw
	}
	return &side, nil
}

// imageDiffJSON contesta diff.json?imagen=1 de un cambio o un rango. a es el @N de antes y b el de después; «antes» es la ruta
// que tenía el archivo si se renombró. Quien llama ya comprobó que se ve el proyecto, que es el permiso de /crudo.
func (s *Server) imageDiffJSON(ctx context.Context, w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, a, b uint64, file string) {
	old, err := cleanPath(r.URL.Query().Get("antes"))
	if err != nil || file == "" {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ruta inválida"})
		return
	}
	if old == "" {
		old = file
	}
	var out imagePair
	out.Before, err = s.imageSideOf(ctx, ref, a, old)
	if err == nil {
		out.After, err = s.imageSideOf(ctx, ref, b, file)
	}
	if err != nil {
		s.writeJSON(w, http.StatusBadGateway, map[string]string{"error": ownFault(ctx, "jig no pudo dar la imagen.", err)})
		return
	}
	if out.Before == nil && out.After == nil {
		s.writeJSON(w, http.StatusNotFound, map[string]string{"error": "Ese archivo o ese cambio no están en el proyecto."})
		return
	}
	out.setDelta()
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", cacheSoloPublico(ref.Project, "private, max-age=86400")) // los dos @N ya no cambian
	_ = json.NewEncoder(w).Encode(out)
}

// propImageMemory es lo que se suma a la versión guardada al comparar una imagen de una propuesta: la base y las dos en base64.
const propImageMemory = 16 << 20

// isImageName dice si por su extensión es una imagen que se compara como imagen.
func isImageName(rel string) bool { return imageExt[strings.ToLower(path.Ext(rel))] != "" }

// inlineImage es una versión de una imagen de una propuesta. No está en ningún @N que /crudo sirva, así que viaja dentro de la
// respuesta como data:, con los mismos topes; dentro de <img> ni un SVG ejecuta nada.
func inlineImage(rel string, data []byte) *imageSide {
	if data == nil {
		return nil
	}
	side := describeImage(rel, data[:min(len(data), vcodigo.ImageHeadBytes)], jigd.CatInfo{Size: int64(len(data)), Hash: proposals.ContentHash(data)})
	if side.shown {
		side.Src = "data:" + imageExt[strings.ToLower(path.Ext(rel))] + ";base64," + base64.StdEncoding.EncodeToString(data)
	}
	return &side
}

// propImageJSON es diff.json?imagen=1 de una propuesta. Como comparar por celdas, pide sesión porque lee la base de jig; quien
// llama ya comprobó que se ve la propuesta.
func (s *Server) propImageJSON(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User, pr proposals.Proposal) {
	if u == nil {
		s.writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "Entra para comparar las imágenes."})
		return
	}
	file, err := cleanPath(r.URL.Query().Get("archivo"))
	if err != nil || imageExt[strings.ToLower(path.Ext(file))] == "" {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ruta inválida"})
		return
	}
	ctx, release, err := s.props.ReserveSides(r.Context(), pr, propImageMemory)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	defer release()
	sides, found, err := s.props.FileSides(ctx, ref.Project, pr, file, proposals.CurrentLimits().FileBytes)
	switch {
	case err != nil:
		s.writeJSON(w, http.StatusInternalServerError, map[string]string{"error": ownFault(ctx, "No pudimos leer el archivo de la propuesta.", err)})
	case !found:
		s.writeJSON(w, http.StatusNotFound, map[string]string{"error": "La versión no toca ese archivo."})
	case sides.Why != "":
		s.writeBuiltJSON(ctx, w, imagePair{Why: strings.ReplaceAll(sides.Why, " por celdas", "")})
	default:
		out := imagePair{Before: inlineImage(sides.OldPath, sides.Before), After: inlineImage(file, sides.After)}
		out.setDelta()
		s.writeBuiltJSON(ctx, w, out)
	}
}
