package escritura

// Aplicar un parche (docs/CODIGO.md, «Aplicar un parche»): se resuelve contra un @N a archivos enteros y entra por donde entra
// todo lo que se escribe aquí, con sus mismas puertas. El parche es contenido ajeno: lo lee `proposals.Service.Prepare`, con
// sus rutas comprobadas (udiff.ValidPath) y sus topes.

import (
	"context"
	"net/http"

	"jighub/internal/proposals"
	"jighub/internal/reglaclaves"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// MaxPatch es lo que puede pesar un parche, como el del formulario de propuestas.
const MaxPatch = 4 << 20

// Patched es un parche ya resuelto: en qué @N encaja, cómo cambia cada archivo (para enseñarlo) y lo que escribiría.
type Patched struct {
	Base    uint64
	Files   []proposals.Change
	Changes []Change
}

// Request es lo que se escribe: motive y notes son de quien lo aplica.
func (p Patched) Request(patch, motive, notes string) Request {
	return Request{Base: p.Base, Motive: motive, Notes: notes, Changes: p.Changes, AllowSecrets: p.Paths(), Patch: patch}
}

// Paths son las rutas que escribe o quita.
func (p Patched) Paths() []string {
	out := make([]string, len(p.Changes))
	for i, c := range p.Changes {
		out[i] = c.Path
	}
	return out
}

// FromPatch resuelve patch contra base (0: la punta). Quien llama decidió antes que u puede proponer o entrar. De las claves
// solo se pide por lo que el parche trae de nuevo: por eso Changes se escribe con AllowSecrets = Paths().
func (s Service) FromPatch(ctx context.Context, p store.Project, patch string, base uint64, allow []string) (Patched, error) {
	var out Patched
	if len(patch) > MaxPatch {
		return out, refuseSaid(http.StatusRequestEntityTooLarge, "too_large", says1(textos.RevisionUnionParcheGrande, MaxPatch>>20))
	}
	if no := ProposalSecrets(reglaclaves.For(ctx, s.JD, p.JigdProject), nil, patch, allow); no != nil {
		return out, no
	}
	files, at, err := s.Props.Prepare(ctx, p, proposals.Input{BaseTx: base, Patch: patch, AllowSecrets: allow, Applying: true})
	if err != nil {
		return out, err
	}
	out.Base, out.Files = at, files
	for _, f := range files {
		if f.Op == "delete" {
			out.Changes = append(out.Changes, Change{Path: f.Path, Delete: true})
			continue
		}
		out.Changes = append(out.Changes, Change{Path: f.Path, Content: f.Content(), Executable: f.Executable})
	}
	return out, nil
}

// Stale son las rutas de req que cambiaron después de su base (el choque que daría escribirlo), sin escribir nada.
func (s Service) Stale(ctx context.Context, project string, req Request) ([]proposals.Clash, uint64, error) {
	return s.examine(ctx, project, req)
}
