package web

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/diseno"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

// Las imágenes de un diseño son privadas mientras no estén en lo publicado: la ruta solo las sirve a su dueña. El marco no
// manda cookies (su origen es opaco), así que el documento del borrador, que solo recibe la dueña, lleva en cada dirección
// una firma que caduca pronto.

const designPassTTL = 10 * time.Minute

func newDesignKey(master []byte) []byte {
	m := hmac.New(sha256.New, master)
	m.Write([]byte("jighub profile design image v1"))
	return m.Sum(nil)
}

func (s *Server) designSign(user uuid.UUID, hash string, expires int64) string {
	return designSignWith(s.designKey, user, hash, expires)
}

func designSignWith(key []byte, user uuid.UUID, hash string, expires int64) string {
	m := hmac.New(sha256.New, key)
	m.Write(user[:])
	m.Write([]byte(hash + "." + strconv.FormatInt(expires, 10)))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil)[:16])
}

// designPass es el «?k=» de una imagen del borrador: caducidad y firma.
func (s *Server) designPass(user uuid.UUID, hash string, now time.Time) string {
	expires := now.Add(designPassTTL).Unix()
	return strconv.FormatInt(expires, 10) + "." + s.designSign(user, hash, expires)
}

func (s *Server) designPassOK(user uuid.UUID, hash, pass string, now time.Time) bool {
	at, sig, _ := strings.Cut(pass, ".")
	expires, err := strconv.ParseInt(at, 10, 64)
	if err != nil || now.Unix() >= expires {
		return false
	}
	for _, key := range append([][]byte{s.designKey}, s.designKeyOld...) {
		if hmac.Equal([]byte(sig), []byte(designSignWith(key, user, hash, expires))) {
			return true
		}
	}
	return false
}

// publishDesign publica el borrador y deja a la vista solo sus imágenes. Si algo falla a medias, quedan privadas.
func (s *Server) publishDesign(ctx context.Context, who store.User, d vbase.SavedDesign) error {
	body, css := d.Source()
	page, err := diseno.Clean(ctx, body, css, s.designRules())
	if err != nil {
		return err
	}
	if err := s.q.HideProfileDesignImages(ctx, who.ID); err != nil {
		return err
	}
	if _, err := s.q.PublishProfileDesign(ctx, who.ID); err != nil {
		return err
	}
	return s.q.ShowProfileDesignImages(ctx, store.ShowProfileDesignImagesParams{UserID: who.ID, Shown: append([]string{}, page.Images...)})
}

// unpublishDesign vuelve al diseño normal; las imágenes, primero, para que un fallo no deje ninguna a la vista.
func (s *Server) unpublishDesign(ctx context.Context, who store.User) error {
	if err := s.q.HideProfileDesignImages(ctx, who.ID); err != nil {
		return err
	}
	return s.q.UnpublishProfileDesign(ctx, who.ID)
}
