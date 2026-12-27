package migrate

// Lo que los textos enlazan y es un archivo subido al origen (internal/issueimport/copiar.go), en las piezas que no son los
// issues: la conversación de los pull requests cerrados, las notas de las versiones y la wiki. Lo que no se puede copiar se anota con
// su dirección y su porqué.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/gallery"
	"jighub/internal/issueimport"
	"jighub/internal/quota"
	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/trunks"
	"jighub/internal/wiki"
)

// noteLeftRef empieza la referencia de las notas de un archivo que no se copió.
const noteLeftRef = "archivo · "

// noteLeft anota en la pieza piece los archivos que no se copiaron.
func (r *runner) noteLeft(ctx context.Context, piece string, left []issueimport.Left) {
	for _, l := range left {
		r.addNote(ctx, piece, noteLeftRef+clip(l.Link, 900), "No se copió: "+oneLine(l.Why), "", l.Link) // idioma: no (se guarda en el informe de la migración)
	}
}

// wikiAssets prepara el texto de una página de la wiki: le pone la dirección del origen a sus archivos y copia las imágenes
// y los demás archivos a la wiki de aquí, con los topes de los issues. Lo que no entra sigue apuntando allí.
func (r *runner) wikiAssets(ctx context.Context, who wiki.Who, ref, body string) string {
	client, ok := r.assetClient()
	if !ok || r.s.Wiki == nil {
		return body
	}
	src, absolute, ok := issueimport.WikiAssets(client)
	if !ok {
		return body
	}
	full := absolute(body)
	if len(full) > wiki.MaxBody {
		full = body
	}
	out, got := issueimport.CopyAssets(ctx, src, &r.tally, issueimport.Sink{
		Picture: func(ctx context.Context, data []byte) (string, error) {
			pic, err := gallery.PreparePicture(ctx, data)
			var bad gallery.UploadError
			switch {
			case errors.As(err, &bad), errors.Is(err, gallery.ErrBroken):
				return "", issueimport.ErrPicture
			case err != nil:
				return "", err
			}
			id, _, err := r.s.Wiki.ImportImage(ctx, r.proj, who, "imagen", pic)
			return wikiStored(id, err)
		},
		File: func(ctx context.Context, name string, data []byte) (string, error) {
			id, _, err := r.s.Wiki.ImportFile(ctx, r.proj, who, name, data)
			return wikiStored(id, err)
		},
		Room: -1,
	}, full)
	for _, l := range got.Left {
		r.addNote(ctx, PieceWiki, noteLeftRef+clip(ref+" "+l.Link, 900), "No se copió: "+oneLine(l.Why), "", l.Link) // idioma: no (se guarda en el informe de la migración)
	}
	if len(out) > wiki.MaxBody {
		return full
	}
	return out
}

// wikiStored es cómo se escribe en una página lo recién guardado en la wiki, o por qué no cupo.
func wikiStored(id uuid.UUID, err error) (string, error) {
	var over *quota.Exceeded
	if errors.As(err, &over) || errors.Is(err, wiki.ErrImagesFull) {
		return "", issueimport.ErrPictureRoom
	}
	return wiki.ImagePath(id), err
}

// assetClient es el cliente con el que pedir los archivos del origen; false donde no se sabe (Bitbucket).
func (r *runner) assetClient() (issueimport.AssetClient, bool) {
	switch p := r.prov.(type) {
	case *GitHub:
		return p.gh, true
	case *GitLab:
		return p.gl, true
	case *Gitea:
		return p.gt, true
	}
	return nil, false
}

// pullAssets copia lo que enlazan los textos importados de un pull request: los del cambio tx o, si quedó como issue, los
// del issue number. origin es su número en el origen. Repetirlo solo pide lo que la vez anterior no entró.
func (r *runner) pullAssets(ctx context.Context, origin int, tx, number int) {
	src, ok := r.assetClient()
	if !ok || r.user == nil || r.s.IssueMgr == nil || r.s.IssueMgr.Pictures == nil {
		return
	}
	pics := r.s.IssueMgr.Pictures
	var texts []issueimport.ImportedText
	prefix := ""
	var err error
	if tx > 0 {
		prefix = r.cp.Base() + "/issues/" // la página de un cambio no está bajo /issues
		rows, lerr := r.s.Q.ListImportedLandTexts(ctx, store.ListImportedLandTextsParams{ProjectID: r.proj.ID, SubjectKey: strconv.Itoa(tx)})
		err = lerr
		for _, row := range rows {
			texts = append(texts, issueimport.ImportedText{ID: row.ID, Body: row.Body})
		}
	} else {
		texts, err = pics.ImportedTexts(ctx, r.cp, number)
	}
	if err != nil {
		r.addNote(ctx, PiecePulls, "#"+strconv.Itoa(origin), "No se pudieron revisar los archivos de sus textos.", "", "") // idioma: no (se guarda en el informe de la migración)
		return
	}
	issueimport.PicturesOf(src, origin)
	for _, t := range texts {
		got, saved := issueimport.CopyText(ctx, pics, src, &r.tally, r.cp, t, *r.user, prefix)
		r.noteLeft(ctx, PiecePulls, got.Left)
		if !saved {
			r.addNote(ctx, PiecePulls, "#"+strconv.Itoa(origin), "Un texto cambió mientras se copiaban sus archivos: sigue apuntando al origen.", "", "") // idioma: no (se guarda en el informe de la migración)
		}
	}
}

// discussionAssets copia lo que enlazan los textos traídos de la discusión number, que en el origen es d. Las rutas quedan
// relativas: valen en la página de la discusión y siguen valiendo si se traslada a otro proyecto. Repetirlo solo pide lo que
// la vez anterior no entró.
func (r *runner) discussionAssets(ctx context.Context, d Discussion, number int) {
	src, ok := r.assetClient()
	if !ok || r.user == nil || r.s.IssueMgr == nil || r.s.IssueMgr.Pictures == nil {
		return
	}
	ref := "#" + strconv.Itoa(d.Number)
	rows, err := r.s.Q.ListImportedDiscussionTexts(ctx, store.ListImportedDiscussionTextsParams{ProjectID: r.proj.ID, SubjectKey: strconv.Itoa(number)})
	if err != nil {
		r.addNote(ctx, PieceDiscussions, ref, "No se pudieron revisar los archivos de sus textos.", "", "") // idioma: no (se guarda en el informe de la migración)
		return
	}
	if g, ok := r.prov.(*GitHub); ok {
		issueimport.PicturesFrom(src, func(ctx context.Context) ([]string, error) { return g.discussionHTML(ctx, d.ID) })
	}
	for _, row := range rows {
		got, saved := issueimport.CopyText(ctx, r.s.IssueMgr.Pictures, src, &r.tally, r.cp, issueimport.ImportedText{ID: row.ID, Body: row.Body}, *r.user, "")
		r.noteLeft(ctx, PieceDiscussions, got.Left)
		if !saved {
			r.addNote(ctx, PieceDiscussions, ref, "Un texto cambió mientras se copiaban sus archivos: sigue apuntando al origen.", "", "") // idioma: no (se guarda en el informe de la migración)
		}
	}
}

// noteAsset antecede al nombre de lo que copian las notas, para que no se confunda con los adjuntos de la versión.
const noteAsset = "nota-"

var noteImageExt = map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif", "image/webp": ".webp"}

// noteFiles guarda como adjuntos de la versión lo que sus notas enlazan y es un archivo del origen, y las deja
// apuntando a ellos: siguen los permisos de la versión y se sirven como sus demás descargas.
func (r *runner) noteFiles(ctx context.Context, who trunks.Actor, rel releases.Release) error {
	src, ok := r.assetClient()
	if !ok || r.s.BaseURL == "" || rel.NotesMD == "" {
		return nil
	}
	have, err := r.s.Releases.Attachments(ctx, rel.ID)
	if err != nil {
		return err
	}
	taken := map[string]bool{}
	kept := map[string]string{} // suma -> nombre de lo que las notas ya copiaron
	for _, a := range have {
		taken[strings.ToLower(a.Name)] = true
		if strings.HasPrefix(a.Name, noteAsset) {
			kept[a.SHA256] = a.Name
		}
	}
	base := strings.TrimRight(r.s.BaseURL, "/") + r.cp.Base() + "/versiones/" + url.PathEscape(rel.Tag) + "/descargar/"
	save := func(ctx context.Context, name string, data []byte) (string, error) {
		// Una copia cortada antes de guardar las notas deja el adjunto puesto: se reconoce por su contenido.
		if same, ok := kept[fmt.Sprintf("%x", sha256.Sum256(data))]; ok {
			return base + url.PathEscape(same), nil
		}
		name = freeName(name, taken)
		a, err := r.s.Releases.AddAttachment(ctx, r.proj, rel, who, name, bytes.NewReader(data))
		var full *quota.Exceeded
		switch {
		case errors.As(err, &full):
			return "", issueimport.ErrPictureRoom
		case releases.IsUserError(err):
			return "", issueimport.AttachmentError(err.Error())
		case err != nil:
			return "", err
		}
		taken[strings.ToLower(a.Name)] = true
		return base + url.PathEscape(a.Name), nil
	}
	issueimport.PicturesOf(src, 0)
	notes, got := issueimport.CopyAssets(ctx, src, &r.tally, issueimport.Sink{
		Picture: func(ctx context.Context, data []byte) (string, error) {
			ext := noteImageExt[http.DetectContentType(data)]
			if ext == "" {
				return "", issueimport.ErrPicture
			}
			return save(ctx, "imagen"+ext, data)
		},
		File: save,
		Room: -1,
	}, rel.NotesMD)
	r.noteLeft(ctx, PieceReleases, got.Left)
	if got.Pictures+got.Files == 0 {
		return nil
	}
	// Lo ya copiado se enlaza aunque se haya cancelado.
	if _, err := r.s.Releases.Update(context.WithoutCancel(ctx), r.proj, who, rel.Tag, nil, &notes, nil); err != nil {
		if !releases.IsUserError(err) {
			return err
		}
		r.addNote(ctx, PieceReleases, rel.Tag+" · notas", "Las notas siguen apuntando al origen: "+oneLine(err.Error()), "", "") // idioma: no (se guarda en el informe de la migración)
	}
	return nil
}

// freeName es name con el prefijo de las notas y, si ya hay uno igual, con un número.
func freeName(name string, taken map[string]bool) string {
	name = noteAsset + name
	if strings.HasSuffix(strings.ToLower(name), ".sha256") {
		name += ".txt"
	}
	ext := path.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for n := 2; taken[strings.ToLower(name)] && n < releases.MaxAttachmentCount+2; n++ {
		name = fmt.Sprintf("%s-%d%s", stem, n, ext)
	}
	return name
}
