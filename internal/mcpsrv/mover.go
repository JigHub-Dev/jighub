package mcpsrv

// Mover, renombrar, duplicar o eliminar un archivo o una carpeta, o cambiar su permiso de ejecución, sin mandar su contenido. Todo lo decide /api/v1 (internal/api/mover.go).

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type moveFilesInput struct {
	Project         string `json:"project" jsonschema:"org/proyecto"`
	Path            string `json:"path" jsonschema:"ruta del archivo o de la carpeta"`
	To              string `json:"to,omitempty" jsonschema:"ruta nueva; si termina en /, se mete en esa carpeta sin cambiar de nombre"`
	Delete          bool   `json:"delete,omitempty" jsonschema:"eliminarlo en vez de moverlo (no lleva to)"`
	Copy            bool   `json:"copy,omitempty" jsonschema:"duplicar: path se queda y to es la copia"`
	Executable      *bool  `json:"executable,omitempty" jsonschema:"poner (true) o quitar (false) el permiso de ejecución de un archivo (sin to ni delete)"`
	BaseTx          uint64 `json:"base_tx,omitempty" jsonschema:"el @N en el que miraste el tronco: si path cambió después, no se escribe"`
	Motive          string `json:"motive,omitempty" jsonschema:"por qué, en una línea"`
	DryRun          bool   `json:"dry_run,omitempty" jsonschema:"solo decir qué cambiaría, sin escribir"`
	AllowMassDelete bool   `json:"allow_mass_delete,omitempty" jsonschema:"confirma un borrado que jig frenó por grande (mass_delete)"`
	// Replace: ver write_files.
	Replace []string `json:"replace,omitempty" jsonschema:"rutas donde confirmas reemplazar casi todo lo que había (likely_clobber)"`
}

func registerMove(srv *mcp.Server, s *session) {
	add(srv, "move_files", "Mover, renombrar, duplicar o eliminar archivos", "Mueve, renombra, copia o elimina un archivo o carpeta, o cambia su permiso de ejecución (executable), sin leerlo (vale para binarios), como un solo cambio; no reemplaza lo que exista; sin permiso de entrar queda como propuesta. Elimina solo lo que te pidieron. Con dry_run dice qué tocaría.", false, s.moveFiles)
}

func (s *session) moveFiles(ctx context.Context, in moveFilesInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	mode := in.Executable != nil
	if strings.TrimSpace(in.Path) == "" || mode && (in.To != "" || in.Delete || in.Copy) || !mode && ((in.To == "") != in.Delete || in.Copy && in.Delete) {
		return "", errors.New("di «path» y una de las tres: «to» (la ruta nueva), «delete» o «executable»")
	}
	body := map[string]any{"path": in.Path}
	if in.To != "" {
		body["to"] = in.To
	}
	if in.Delete {
		body["delete"] = true
	}
	if in.Copy {
		body["copy"] = true
	}
	if mode {
		body["executable"] = *in.Executable
	}
	if in.BaseTx > 0 {
		body["base_tx"] = in.BaseTx
	}
	if in.Motive != "" {
		body["motive"] = in.Motive
	}
	if in.DryRun {
		body["dry_run"] = true
	}
	if in.AllowMassDelete {
		body["allow_mass_delete"] = true
	}
	if len(in.Replace) > 0 {
		body["replace"] = in.Replace
	}
	var out struct {
		BaseTx   uint64 `json:"base_tx"`
		Tx       uint64 `json:"tx"`
		Proposal int    `json:"proposal"`
		Pending  bool   `json:"pending_approval"`
		Approval string `json:"approval"`
		Next     string `json:"next"`
		Changes  []struct {
			Path string `json:"path"`
			To   string `json:"to"`
		} `json:"changes"`
		writeNotices
	}
	if err := s.post(ctx, base+"/move", body, &out); err != nil {
		return "", writeFailure(ctx, err)
	}
	if in.DryRun {
		var b strings.Builder
		fmt.Fprintf(&b, "No se escribió nada. Sobre @%d tocaría %d archivos:", out.BaseTx, len(out.Changes))
		for _, c := range out.Changes {
			switch {
			case mode && *in.Executable:
				fmt.Fprintf(&b, "\nhace ejecutable %s", oneLine(c.Path, 300))
			case mode:
				fmt.Fprintf(&b, "\nquita el permiso de ejecución a %s", oneLine(c.Path, 300))
			case c.To == "":
				fmt.Fprintf(&b, "\nelimina %s", oneLine(c.Path, 300))
			case in.Copy:
				fmt.Fprintf(&b, "\ncopia %s en %s", oneLine(c.Path, 300), oneLine(c.To, 300))
			default:
				fmt.Fprintf(&b, "\nmueve %s a %s", oneLine(c.Path, 300), oneLine(c.To, 300))
			}
		}
		return b.String(), nil
	}
	switch {
	case out.Proposal > 0:
		return out.after(ctx, fmt.Sprintf("No entró al tronco: quedó como propuesta %s#%d.\n%s", in.Project, out.Proposal, proposalFollow(out.Proposal))), nil
	case out.Pending:
		return out.after(ctx, strings.TrimSpace(fmt.Sprintf("No entró todavía: espera la aprobación %s. %s", oneLine(out.Approval, 40), oneLine(out.Next, 800)))), nil
	}
	done := fmt.Sprintf("Hecho en %s @%d.", in.Project, out.Tx)
	if !mode && !in.Copy { // lo que se movió o se borró deja enlaces atrás
		done += "\nDocumentación que lo nombraba: check_doc_links (enlaces rotos de los .md) y stale_docs (wiki y .md)."
	}
	return out.after(ctx, done), nil
}
