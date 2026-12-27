package web

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"

	"jighub/internal/diseno"
	"jighub/internal/espacio"
	"jighub/internal/idioma"
	"jighub/internal/imaging"
	"jighub/internal/quota"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// Las imágenes de un diseño se traen al guardarlo, pasan por internal/imaging (solo JPEG y PNG, recodificadas: no queda ningún
// dato de cámara) y cuentan en el espacio de la persona.

const (
	maxDesignSource = 2 << 20 // lo que se admite de cada imagen de origen
	maxDesignImage  = 1 << 20 // y lo que ocupa ya recodificada
	maxDesignTotal  = 8 << 20 // todas las de un perfil
	designSide      = 1600    // el lado mayor de lo que se guarda
)

var (
	errDesignImageFormat = idioma.NuevoError(textos.ComunidadPortalDisenoSoloJPG)
	errDesignImageSize   = idioma.NuevoError(textos.ComunidadPortalDisenoPesa)
)

// Traer imágenes ocupa huecos del proxy, que son de todos: cada cuenta tiene una descarga a la vez y diez por minuto.
var (
	designFetches  = newLimiter(10, time.Minute)
	designFetching sync.Map // cuentas con una descarga en curso
)

// recodeDesignImage valida una imagen ajena y la vuelve a escribir desde sus píxeles.
func recodeDesignImage(ctx context.Context, data []byte) ([]byte, string, error) {
	if len(data) > maxDesignSource {
		return nil, "", errDesignImageSize
	}
	img, err := imaging.Open(ctx, data, imaging.Limits{MaxSide: 4096, MaxPixels: 4096 * 4096, Output: designSide * designSide})
	if errors.Is(err, imaging.ErrFormat) {
		return nil, "", errDesignImageFormat
	}
	if err != nil {
		return nil, "", err
	}
	defer img.Close()
	w, h := img.Size()
	if long := max(w, h); long > designSide {
		w, h = max(w*designSide/long, 1), max(h*designSide/long, 1)
	}
	out := img.Render(image.Rectangle{}, w, h, false)
	var b bytes.Buffer
	ctype := "image/jpeg"
	if out.Opaque() {
		err = jpeg.Encode(&b, out, &jpeg.Options{Quality: 82})
	} else {
		ctype = "image/png"
		err = png.Encode(&b, out)
	}
	if err != nil {
		return nil, "", err
	}
	if b.Len() > maxDesignImage {
		return nil, "", errDesignImageSize
	}
	return b.Bytes(), ctype, nil
}

// freshImage es una imagen recién traída y recodificada, todavía sin guardar.
type freshImage struct {
	hash, Src, ctype string
	Data             []byte `json:"-"`
}

// downloadDesignImages trae las imágenes que faltan. by es la cuenta que guarda (el tope de descargas es suyo); owner, de
// quién es el diseño (una persona o una organización); total, lo que ya ocupan sus imágenes. add es lo que suman las nuevas.
func (s *Server) downloadDesignImages(ctx context.Context, by, owner uuid.UUID, images []string, have map[string]bool, total int64) (fresh []freshImage, add int64, failed []string) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	busy, waiting := false, 0
	if slices.ContainsFunc(images, func(src string) bool { return !have[src] }) {
		if _, busy = designFetching.LoadOrStore(by, true); !busy {
			defer designFetching.Delete(by)
		}
	}
	for _, src := range images {
		if have[src] {
			continue
		}
		fail := func(why string) {
			failed = append(failed, textos.ComunidadPortalDisenoImagen.T(ctx, clip(src, 60), why))
		}
		// El diseño solo enseña copias guardadas, y el proxy no llega a la propia máquina.
		if _, own := s.img.Own(src); own {
			fail(textos.ComunidadPortalDisenoMismoSitio.T(ctx))
			continue
		}
		if busy || !designFetches.allow(by.String()) {
			waiting++
			continue
		}
		data, _, err := s.img.Fetch(ctx, by.String(), src) // el tope de descargas es por cuenta
		if err != nil {
			fail(textos.ComunidadPortalDisenoNoTraida.T(ctx))
			continue
		}
		out, ctype, err := recodeDesignImage(ctx, data)
		switch {
		case err != nil:
			fail(idioma.Mensaje(ctx, imageError(err)))
		case total+add+int64(len(out)) > maxDesignTotal:
			fail(textos.ComunidadPortalDisenoNoCabe.T(ctx))
		default:
			sum := sha256.Sum256(append(owner[:], out...))
			fresh = append(fresh, freshImage{hash: hex.EncodeToString(sum[:16]), Src: src, ctype: ctype, Data: out})
			add += int64(len(out))
		}
	}
	if waiting > 0 { // un solo aviso: van en la cookie de la respuesta
		failed = append([]string{textos.ComunidadPortalDisenoDespues.T(ctx, idioma.Numero(ctx, waiting))}, failed...)
	}
	return fresh, add, failed
}

// fetchDesignImages trae y guarda las imágenes que un diseño pide y todavía no están. Devuelve lo que se quitó o no se pudo.
func (s *Server) fetchDesignImages(ctx context.Context, who store.User, d vbase.SavedDesign) (removed, failed []string, err error) {
	body, css := d.Source()
	page, err := diseno.Clean(ctx, body, css, s.designRules())
	if err != nil {
		return nil, nil, err
	}
	rows, err := s.q.ListProfileDesignImages(ctx, who.ID)
	if err != nil {
		return nil, nil, err
	}
	have, total := map[string]bool{}, int64(0)
	for _, r := range rows {
		have[r.Src], total = true, total+int64(r.Size)
	}
	got, add, failed := s.downloadDesignImages(ctx, who.ID, who.ID, page.Images, have, total)
	var fresh []store.PutProfileDesignImageParams
	for _, g := range got {
		fresh = append(fresh, store.PutProfileDesignImageParams{UserID: who.ID, Hash: g.hash, Src: g.Src, ContentType: g.ctype, Data: g.Data})
	}
	if len(fresh) == 0 {
		return page.Removed, failed, nil
	}
	put := func(ctx context.Context, q store.Querier) error {
		for _, p := range fresh {
			if err := q.PutProfileDesignImage(ctx, p); err != nil {
				return err
			}
		}
		return nil
	}
	return page.Removed, failed, s.storeDesignImages(ctx, func(context.Context) (espacio.Owner, error) { return espacio.Person(who.ID), nil }, add, put)
}

// storeDesignImages guarda las imágenes nuevas contando lo que ocupan contra el espacio de su dueño.
func (s *Server) storeDesignImages(ctx context.Context, owner func(context.Context) (espacio.Owner, error), add int64, put func(context.Context, store.Querier) error) error {
	if !s.space.Enforced() {
		return put(ctx, s.q)
	}
	o, err := owner(ctx)
	if err != nil {
		return err
	}
	_, err = s.space.Balance(ctx, o, add, put)
	var full *quota.Exceeded
	if errors.As(err, &full) && full.Installation {
		return errString(textos.ComunidadPortalDisenoNoGuardado.T(ctx, idioma.Mensaje(ctx, full)))
	}
	if errors.As(err, &full) {
		return errString(textos.ComunidadPortalDisenoSinEspacio.T(ctx))
	}
	return err
}
