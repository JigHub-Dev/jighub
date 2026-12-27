package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// Un adjunto copiado que nombra un comentario de un cambio se baja desde la página del cambio, y solo lo recibe quien puede
// leer ese comentario.
func TestAdjuntoDeUnComentarioDeUnCambio(t *testing.T) {
	w := newWikiEnv(t)
	ctx := context.Background()
	const cambio = "/equipo/jig/cambio/1"
	expect(t, w.as(w.carla).cpost(t, cambio+"/comentarios", url.Values{"body": {"adjunto"}}), http.StatusSeeOther)
	cid := uuid.MustParse(w.text(t, `SELECT id::text FROM conv_comments WHERE subject_kind = 'land' AND role = 'comment'`))
	id := uuid.New()
	if err := w.q.InsertImportedFile(ctx, store.InsertImportedFileParams{ID: id, ProjectID: w.project.ID, CommentID: cid,
		UploaderID: mustUser(t, w.env, "carla").ID, Data: []byte("registro"), FileName: "registro.log"}); err != nil {
		t.Fatal(err)
	}
	w.sql(t, `UPDATE conv_comments SET body = $2 WHERE id = $1`, cid, "[registro.log](-/archivo/"+id.String()+")")
	file := "/equipo/jig/cambio/-/archivo/" + id.String()

	if b := body(w.get(t, cambio)); !strings.Contains(b, `href="`+file+`"`) {
		t.Error("la página del cambio no enlaza el adjunto donde existe")
	}
	w.ve(t, file, nil, http.StatusOK)

	// Proyecto privado: quien no lo lee no recibe nada.
	w.sql(t, `UPDATE projects SET visibility = 'private' WHERE id = $1`, w.project.ID)
	w.ve(t, file, nil, http.StatusNotFound)
	w.ve(t, file, w.leo, http.StatusNotFound)
	w.ve(t, file, w.carla, http.StatusOK)

	// Oculto por moderación: solo quien modera, aunque los demás lean el proyecto.
	expect(t, w.as(w.ana).cpost(t, "/equipo/jig/comentarios/"+cid.String()+"/ocultar", url.Values{"motivo": {"fuera-de-tema"}}), http.StatusSeeOther)
	w.ve(t, file, w.carla, http.StatusNotFound)
	w.ve(t, file, w.ana, http.StatusOK)
}
