package web

// Dónde se guardan las imágenes que una importación copia del origen (internal/issueimport/imagenes.go): se recodifican como
// las subidas a mano y ocupan el espacio de quien importa. Entran ya publicadas en su texto, fuera del tope por hora.

import (
	"context"
	"errors"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/gallery"
	"jighub/internal/issueimport"
	"jighub/internal/quota"
	"jighub/internal/store"
)

type importedPictures struct{ s *Server }

// ImportedTexts implementa issueimport.PictureStore.
func (i importedPictures) ImportedTexts(ctx context.Context, p conv.Project, number int) ([]issueimport.ImportedText, error) {
	rows, err := i.s.q.ListImportedIssueTexts(ctx, store.ListImportedIssueTextsParams{ProjectID: p.ID, SubjectKey: strconv.Itoa(number)})
	out := make([]issueimport.ImportedText, len(rows))
	for n, r := range rows {
		out[n] = issueimport.ImportedText{ID: r.ID, Body: r.Body}
	}
	return out, err
}

// AddPicture implementa issueimport.PictureStore.
func (i importedPictures) AddPicture(ctx context.Context, p conv.Project, comment, uploader uuid.UUID, data []byte) (string, error) {
	pic, err := gallery.PreparePicture(ctx, data)
	var bad gallery.UploadError
	switch {
	case errors.As(err, &bad), errors.Is(err, gallery.ErrBroken):
		return "", issueimport.ErrPicture
	case err != nil:
		return "", err
	}
	id := uuid.New()
	err = i.charge(ctx, uploader, len(pic.Data), func(ctx context.Context, q store.Querier, by uuid.UUID) error {
		return q.InsertLoadedImage(ctx, store.InsertLoadedImageParams{ID: id, ProjectID: p.ID, CommentID: comment, UploaderID: by, Mime: pic.MIME, Data: pic.Data})
	})
	return conv.IssueImagePath(id), err
}

// AddFile implementa issueimport.FileStore: el archivo se guarda tal cual y solo se entrega como descarga.
func (i importedPictures) AddFile(ctx context.Context, p conv.Project, comment, uploader uuid.UUID, name string, data []byte) (string, error) {
	if name = conv.FileName(name); name == "" {
		name = "archivo"
	}
	id := uuid.New()
	err := i.charge(ctx, uploader, len(data), func(ctx context.Context, q store.Querier, by uuid.UUID) error {
		return q.InsertImportedFile(ctx, store.InsertImportedFileParams{ID: id, ProjectID: p.ID, CommentID: comment, UploaderID: by, Data: data, FileName: name})
	})
	return conv.IssueFilePath(id), err
}

// charge guarda con insert a cuenta de quien importa, si le quedan size bytes.
func (i importedPictures) charge(ctx context.Context, uploader uuid.UUID, size int, insert func(context.Context, store.Querier, uuid.UUID) error) error {
	u, err := i.s.q.GetUser(ctx, uploader)
	if err != nil {
		return err
	}
	if !i.s.space.Enforced() {
		return insert(ctx, i.s.q, u.ID)
	}
	owner, err := i.s.payerOf(ctx, u)
	if err != nil {
		return err
	}
	_, err = i.s.space.Balance(ctx, owner, int64(size), func(ctx context.Context, q store.Querier) error { return insert(ctx, q, u.ID) })
	var full *quota.Exceeded
	if errors.As(err, &full) {
		return issueimport.ErrPictureRoom
	}
	return err
}

// SetImportedText implementa issueimport.PictureStore.
func (i importedPictures) SetImportedText(ctx context.Context, comment uuid.UUID, old, body string) error {
	n, err := i.s.q.SetImportedText(ctx, store.SetImportedTextParams{ID: comment, OldBody: old, Body: body})
	if err == nil && n == 0 {
		return errors.New("el texto cambió mientras se copiaban sus imágenes")
	}
	return err
}
