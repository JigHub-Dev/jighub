package mcpsrv

// Restaurar un archivo o una carpeta como estaba en un @N con una llamada. Todo lo decide /api/v1 (internal/api/restaurar.go).

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type restoreInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Path    string `json:"path" jsonschema:"ruta del archivo o de la carpeta"`
	Tx      uint64 `json:"tx" jsonschema:"N del cambio @N del que se toma la versión"`
	Trunk   string `json:"trunk,omitempty" jsonschema:"tronco al que pertenece tx si no es principal; lo que se escribe va siempre a principal"`
	BaseTx  uint64 `json:"base_tx,omitempty" jsonschema:"el @N en el que miraste el tronco: si el archivo o la carpeta cambió después, no se escribe"`
	Motive  string `json:"motive,omitempty" jsonschema:"por qué, en una línea"`
	DryRun  bool   `json:"dry_run,omitempty" jsonschema:"solo decir qué cambiaría, sin escribir"`
	// AllowSecrets es lo que confirma un `possible_secret`.
	AllowSecrets []string `json:"allow_secrets,omitempty" jsonschema:"rutas tomadas por claves que no lo son (422 possible_secret)"`
	// AllowMassDelete: ver move_files.
	AllowMassDelete bool `json:"allow_mass_delete,omitempty" jsonschema:"confirma un borrado que jig frenó por grande (mass_delete)"`
	// Replace: ver write_files.
	Replace []string `json:"replace,omitempty" jsonschema:"rutas donde confirmas reemplazar casi todo lo que había (likely_clobber)"`
	idemInput
}

func registerRestore(srv *mcp.Server, s *session) {
	addCreate(srv, "restore_file", "Restaurar un archivo o una carpeta", "Deja un archivo o carpeta como estaba en un @N (en una carpeta, borra lo que entonces no estaba), como un cambio nuevo; sin permiso de entrar queda como propuesta. Hasta 200 archivos y 8 MiB. Con dry_run dice qué cambiaría.", s.restoreFile)
}

func (s *session) restoreFile(ctx context.Context, in restoreInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(in.Path) == "" || in.Tx == 0 {
		return "", errors.New("faltan «path» y «tx»")
	}
	body := map[string]any{"path": in.Path, "tx": in.Tx}
	if len(in.AllowSecrets) > 0 {
		body["allow_secrets"] = in.AllowSecrets
	}
	from := ""
	if in.Trunk != "" && in.Trunk != "principal" {
		body["trunk"], from = in.Trunk, oneLine(in.Trunk, 100)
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
		URL      string `json:"url"`
		Approval string `json:"approval"`
		Next     string `json:"next"`
		Changes  []struct {
			Path   string `json:"path"`
			Action string `json:"action"`
			Moved  string `json:"moved"`
		} `json:"changes"`
		writeNotices
	}
	if err := s.post(ctx, base+"/restore", body, &out); err != nil {
		return "", writeFailure(ctx, err)
	}
	if in.DryRun {
		var b strings.Builder
		fmt.Fprintf(&b, "No se escribió nada. Restaurar desde %s@%d cambiaría %d archivos sobre @%d:", from, in.Tx, len(out.Changes), out.BaseTx)
		for _, c := range out.Changes {
			fmt.Fprintf(&b, "\n%s %s", c.Action, oneLine(c.Path, 300))
			if c.Moved != "" {
				fmt.Fprintf(&b, " (movido: %s)", oneLine(c.Moved, 300))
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
	said := fmt.Sprintf("Restaurado en %s @%d.", in.Project, out.Tx)
	if out.URL != "" {
		said += "\n" + oneLine(out.URL, 300)
	}
	return out.after(ctx, said+"\ntrunk_status con change dice cómo va su verificación."), nil
}
