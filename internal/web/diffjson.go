package web

import (
	"encoding/json"
	"io"
	"path"
	"strings"

	"jighub/internal/jigd"
	"jighub/internal/mensaje"
)

type islandFile struct {
	Path    string `json:"path"`
	OldPath string `json:"old_path,omitempty"`
	Op      string `json:"op"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
	Diff    string `json:"diff,omitempty"`
	Binary  bool   `json:"binary,omitempty"`
	// Image: por su nombre es una imagen; la isla enseña antes y después y pide los datos con ?imagen=1 (comparar_imagenes.go).
	Image bool `json:"image,omitempty"`
	// Cells: «tabla», «cuaderno» o «documento» (un markdown); la isla ofrece comparar por celdas y pide los datos con ?celdas=1 (comparar_celdas.go).
	Cells string `json:"cells,omitempty"`
	// Generated: por su nombre lo escribe una herramienta; si cambia mucho, la isla pliega su diff (diff_generados.go).
	Generated bool `json:"generated,omitempty"`
	Truncated bool `json:"truncated,omitempty"`
	// Pending: tiene líneas cambiadas pero su texto no viajó; la isla lo pide con ?archivo= al elegirlo.
	Pending bool   `json:"pending,omitempty"`
	Note    string `json:"note,omitempty"`
	// EmptyDir: la entrada es una carpeta sin archivos, no un archivo vacío.
	EmptyDir bool `json:"empty_dir,omitempty"`
	// Gone: el diff ya no está guardado y no se pudo rearmar (Note dice por qué). Aviso: se enseña, pero no es el que se revisó.
	Gone  bool   `json:"gone,omitempty"`
	Aviso string `json:"aviso,omitempty"`
	// Hash identifica este diff: lo que la persona marcó como visto vale mientras el hash sea el mismo (vistos.go).
	Hash string `json:"hash"`
}

// diffJSON escribe el diff con el contrato de la isla del diff (docs/diseno/SISTEMA-DE-DISENO.md).
func diffJSON(w io.Writer, d jigd.Diff, text ...func(jigd.FileDiff) string) error {
	out := struct {
		Files   []islandFile   `json:"files"`
		Added   int            `json:"added"`
		Removed int            `json:"removed"`
		Label   jigd.DiffLabel `json:"label"`
	}{Added: d.Added, Removed: d.Removed, Label: d.Label, Files: make([]islandFile, 0, len(d.Files))}
	out.Label.Motive = mensaje.Titulo(out.Label.Motive)
	for _, f := range d.Files {
		file := islandFile{Path: f.Path, OldPath: f.OldPath, Op: f.Op, Added: f.Added, Removed: f.Removed, Diff: f.Diff, Note: f.Note, Binary: f.Binary, Hash: fileHash(f),
			Image: imageExt[strings.ToLower(path.Ext(f.Path))] != "", Cells: cellsKind(f.Path), Generated: isGenerated(f.Path)}
		if len(text) > 0 { // después del hash: la función de cada tramo no cambia lo que ya se marcó como visto
			file.Diff = text[0](f)
		}
		if f.NoteCode == jigd.NoteEmptyDir {
			file.EmptyDir, file.Note = true, ""
		}
		if f.NoteCode == jigd.NoteBinary {
			file.Binary = true
		}
		if f.NoteCode == jigd.NoteTooLarge {
			file.Truncated = true
		}
		file.Pending = f.Diff == "" && !file.Binary && !file.Truncated && f.Added+f.Removed > 0
		out.Files = append(out.Files, file)
	}
	return json.NewEncoder(w).Encode(out)
}
