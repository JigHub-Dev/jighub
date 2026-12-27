package web

import (
	"errors"
	"io"
	"net/http"
	"time"

	"jighub/internal/avatar"
	"jighub/internal/idioma"
	"jighub/internal/imaging"
	"jighub/internal/tope"
)

// imageUploads acota cuántas imágenes ya recibidas se procesan a la vez: cada una retiene unos megas.
var imageUploads = tope.New(8, 1, 2*time.Second)

// receiveImage recibe el cuerpo entero (a disco si es grande, con ritmo mínimo) y solo entonces toma un hueco para procesarlo:
// quien sube despacio no ocupa ninguno. Deja en r.Body lo recibido, o el fallo de recibirlo para que lo cuente quien lee el
// formulario. Sin hueco contesta aquí y ok es false; con ok, done se llama siempre.
func (s *Server) receiveImage(w http.ResponseWriter, r *http.Request, back string, limit int64) (done func(), ok bool) {
	got, err := tope.Receive(r.Context(), w, r.ContentLength, http.MaxBytesReader(w, r.Body, limit))
	var busy *tope.MemoryError
	if errors.As(err, &busy) {
		s.jigdFail(w, r, err)
		return nil, false
	}
	if err != nil {
		r.Body = io.NopCloser(failedBody{err})
		return func() {}, true
	}
	r.Body = got
	release := func() {}
	if got.Size > 64<<10 {
		slot, free := imageUploads.Acquire(r.Context())
		if !free {
			_ = got.Close()
			if r.Context().Err() == nil {
				s.finish(w, r, back, imageError(imaging.ErrBusy), "")
			}
			return nil, false
		}
		release = slot
	}
	return func() { release(); _ = got.Close() }, true
}

// failedBody devuelve a quien lee el fallo que ya dio la recepción.
type failedBody struct{ err error }

func (b failedBody) Read([]byte) (int, error) { return 0, b.err }

// imageError cambia un rechazo de imaging o de la memoria por su texto; lo demás vuelve igual.
func imageError(err error) error {
	var bad imaging.Error
	if errors.As(err, &bad) {
		return errString(bad.Error())
	}
	var full *tope.MemoryError
	if errors.As(err, &full) {
		return errString(full.UserMessage())
	}
	for _, own := range []error{avatar.ErrSize, avatar.ErrType, avatar.ErrPixels, avatar.ErrBroken} {
		if errors.Is(err, own) {
			var con interface{ Texto() idioma.Texto }
			if errors.As(own, &con) {
				return comTextErr{errString(own.Error()), con.Texto()}
			}
			return errString(own.Error())
		}
	}
	return err
}
