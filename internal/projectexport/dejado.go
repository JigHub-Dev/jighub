package projectexport

// Lo dejado en pedidos («Lo que te dejó»): la versión actual de cada archivo en dejado/issue-N/ o dejado/@N/, con su índice,
// y las pruebas de los pedidos en dejado/pruebas.json.

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/issues"
	"jighub/internal/store"
	"jighub/internal/tapado"
	"jighub/internal/textos"
)

type leftDoc struct {
	Issue  int32     `json:"issue,omitempty"`
	Change int64     `json:"cambio,omitempty"` // el @N, si no es de un issue
	Name   string    `json:"nombre"`
	Rev    int32     `json:"version"`
	Bytes  int64     `json:"bytes"`
	By     string    `json:"autor"`
	At     time.Time `json:"cuando"`
	Path   string    `json:"ruta,omitempty"` // vacío: no va en el archivo
}

var sinBarras = strings.NewReplacer("/", "_", `\`, "_")

func (w *writing) left(ctx context.Context) error {
	rows, err := w.s.Q.ExportRequestFiles(ctx, w.p.ID)
	if err != nil || len(rows) == 0 {
		return err
	}
	docs := make([]leftDoc, 0, len(rows))
	var used int64
	out := 0
	for _, r := range rows {
		doc := leftDoc{Name: r.Name, Rev: r.Rev, Bytes: r.Bytes, By: r.CreatedByName, At: r.UpdatedAt.Time.UTC()}
		var dir string
		if r.IssueNumber != nil {
			doc.Issue = *r.IssueNumber
			dir = "dejado/issue-" + strconv.Itoa(int(doc.Issue))
		} else {
			doc.Change = val(r.ChangeTx)
			dir = "dejado/@" + strconv.FormatInt(doc.Change, 10)
		}
		if used+r.Bytes > w.max.LeftFilesBytes {
			out++
			docs = append(docs, doc)
			continue
		}
		data, err := w.s.Q.GetRequestFileData(ctx, store.GetRequestFileDataParams{ProjectID: w.p.ID, FileID: r.ID, Rev: r.Rev})
		if errors.Is(err, pgx.ErrNoRows) { // lo quitaron mientras se exportaba
			continue
		}
		if err != nil {
			return err
		}
		file, actual, ok, err := w.b.create(dir+"/"+sinBarras.Replace(r.Name), zip.Deflate, false)
		if err != nil {
			return err
		}
		if ok { // si no, sale en el índice sin ruta
			if _, err := file.Write(data); err != nil {
				return err
			}
			used += int64(len(data))
			doc.Path = actual
			w.idx.Left++
		}
		docs = append(docs, doc)
	}
	if out > 0 {
		w.noteT(func(ctx context.Context) string {
			return textos.EntregaADejadoFuera.T(ctx, w.max.LeftFilesBytes>>20, out)
		})
	}
	return w.b.json("dejado/indice.json", docs)
}

type proofDoc struct {
	Issue   int32          `json:"issue,omitempty"`
	Change  int64          `json:"cambio,omitempty"` // el @N, si no es de un issue
	Rev     int32          `json:"version"`
	What    string         `json:"que_cambia"`
	TryURL  string         `json:"enlace,omitempty"`
	Shots   []proofShotDoc `json:"capturas,omitempty"`
	Changes []int64        `json:"cambios,omitempty"` // los @N que demuestra
	By      string         `json:"autor"`
	At      time.Time      `json:"cuando"`
}

// proofShotDoc nombra los archivos dejados de un par; su contenido no se repite aquí.
type proofShotDoc struct {
	Caption string        `json:"pie,omitempty"`
	Before  *proofFileDoc `json:"antes,omitempty"`
	After   *proofFileDoc `json:"despues,omitempty"`
}

type proofFileDoc struct {
	Name string `json:"nombre"`
	Rev  int    `json:"version"`
}

func proofFile(f *issues.ProofFile) *proofFileDoc {
	if f == nil {
		return nil
	}
	return &proofFileDoc{Name: f.Name, Rev: f.Rev}
}

func (w *writing) proofs(ctx context.Context) error {
	rows, err := w.s.Q.ExportRequestProofs(ctx, w.p.ID)
	if err != nil || len(rows) == 0 {
		return err
	}
	docs := make([]proofDoc, 0, len(rows))
	for _, r := range rows {
		doc := proofDoc{Rev: r.Rev, What: tapado.Para(ctx, w.p.ID, r.What), TryURL: tapado.Para(ctx, w.p.ID, r.TryUrl),
			Changes: r.Changes, By: r.CreatedByName, At: r.CreatedAt.Time.UTC()}
		if r.IssueNumber != nil {
			doc.Issue = *r.IssueNumber
		} else {
			doc.Change = val(r.ChangeTx)
		}
		var shots []issues.ProofShot
		if err := json.Unmarshal(r.Shots, &shots); err != nil {
			return err
		}
		for _, x := range shots {
			doc.Shots = append(doc.Shots, proofShotDoc{Caption: tapado.Para(ctx, w.p.ID, x.Caption), Before: proofFile(x.Before), After: proofFile(x.After)})
		}
		docs = append(docs, doc)
	}
	w.idx.Proofs = len(docs)
	return w.b.json("dejado/pruebas.json", docs)
}
