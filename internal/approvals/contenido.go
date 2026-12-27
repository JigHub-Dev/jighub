package approvals

// Lo que cambiaría un cambio retenido, listo para enseñar: la web (Aprobaciones), la API, `jh` y /mcp leen de aquí, así que las
// claves se tapan una sola vez (también las del motivo y la tarea) y todos dicen lo mismo de un archivo sin texto. No está en el tronco: lo da jig con `approval` y
// `diff`. Quién puede verlo (un miembro del proyecto) lo decide quien llama.

import (
	"context"

	"jighub/internal/claves"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/tapado"
	"jighub/internal/textos"
)

// ValidID dice si id tiene la forma de una aprobación de jig («A12»).
func ValidID(id string) bool { return idRE.MatchString(id) }

// HeldFile es un archivo de lo retenido.
type HeldFile struct {
	jigd.FileDiff      // Diff va con las claves tapadas; vacío si Note dice por qué
	Uncounted     bool // jig no contó líneas: no se enseña «+N −N»
	Withheld      bool // tiene demasiadas cadenas que parecen claves: no se enseña nada
}

// NoteIn es Note en el idioma de ctx, para lo que pone heldFile; Note va en español (API, MCP y `jh`).
func (f HeldFile) NoteIn(ctx context.Context) string {
	for _, t := range []idioma.Texto{textos.RevisionCompararRetenidoClaves, textos.RevisionCompararRetenidoBinario, textos.RevisionCompararRetenidoSoloRuta} {
		if f.Note == t.En(idioma.ES) {
			return t.T(ctx)
		}
	}
	return f.Note
}

// Content es lo retenido por una zona.
type Content struct {
	Approval               jigd.Approval
	Supported              bool // false: el jigd no da el contenido
	Added, Removed, Hidden int
	Files                  []HeldFile
}

// ReadHeld lee la aprobación id del tronco que fije el ctx (jigd.WithTrunk) y su contenido; path acota a un archivo.
func ReadHeld(ctx context.Context, jd *jigd.Client, project, id, path string) (Content, error) {
	if !ValidID(id) {
		return Content{}, ErrNotFound
	}
	a, err := jd.Approval(ctx, project, id)
	if jigd.IsNotFound(err) {
		return Content{}, ErrNotFound
	} else if err != nil {
		return Content{}, err
	}
	d, ok, err := jd.HeldDiff(ctx, project, id, path, false)
	if err != nil {
		return Content{}, err
	}
	a.Motive, a.Task = tapado.Texto(a.Motive), tapado.Texto(a.Task)
	out := Content{Approval: a, Supported: ok, Added: d.Added, Removed: d.Removed, Hidden: d.Hidden, Files: make([]HeldFile, 0, len(d.Files))}
	for _, f := range d.Files {
		out.Files = append(out.Files, heldFile(f))
	}
	return out, nil
}

// heldFile tapa las claves y explica un archivo sin texto.
func heldFile(f jigd.FileDiff) HeldFile {
	// Un archivo con `note` no tiene líneas contadas, y un renombre sin cambios no tiene ninguna: «+0 −0» diría otra cosa.
	moved := f.Op == "rename" && f.Diff == "" && f.Note == "" && !f.Binary && f.Added+f.Removed == 0
	out := HeldFile{FileDiff: f, Uncounted: moved || f.Diff == "" && (f.Note != "" || f.Binary)}
	switch {
	case f.Diff != "":
		if text, safe := claves.RedactFile(f.Diff); safe {
			out.Diff = text
		} else {
			out.Diff, out.Withheld = "", true
			out.Note = textos.RevisionCompararRetenidoClaves.En(idioma.ES)
		}
	case f.Binary && f.Note == "":
		out.Note = textos.RevisionCompararRetenidoBinario.En(idioma.ES)
	case moved:
		out.Note = textos.RevisionCompararRetenidoSoloRuta.En(idioma.ES)
	}
	return out
}
