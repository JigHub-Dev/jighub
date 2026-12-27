package onboarding

// Restaurar un respaldo anterior puede traer de vuelta en jig un proyecto borrado del todo después de él. Cuando quien administra
// confirma su borrado (web/borrados_restaurados.go), aquí se quita de jig, reconocido por su identificador (internal/purgados).
// El nombre solo sirve para pedírselo a jig, y antes jig tiene que contestar que sigue siendo de ese identificador. Ante la duda
// no se borra y se dice.

import (
	"context"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/codesearch"
	"jighub/internal/jigd"
	"jighub/internal/purgados"
	"jighub/internal/rls"
	"jighub/internal/textos"
)

// DeleteRestoredInJig quita de jig el proyecto de g, si jig lo tiene y nadie en jighub lo sigue usando. kept dice por qué no se
// borró habiendo algo que mirar; «»: borrado, o no había. Se llama cuando ya no queda su fila: con el nombre en duda, jig no deja.
func (s *Service) DeleteRestoredInJig(ctx context.Context, g purgados.GoneProject) (kept string, err error) {
	if g.JigID == "" {
		return textos.EntregaDRestoredUnknown.T(ctx), nil
	}
	// Lo confirmó la administración y cruza organizaciones: el nombre en jig no es de ninguna.
	ctx, cancel := context.WithTimeout(authz.AsSystem(rls.Maintenance(ctx, "borrar en jig lo que un respaldo trajo de vuelta")), undoTimeout) // idioma: no, registro
	defer cancel()
	names, ids, err := s.JD.ProjectIDs(ctx)
	if err != nil {
		return "", err
	}
	if len(ids) == 0 && len(names) > 0 {
		return textos.EntregaDRestoredNoIDs.T(ctx), nil
	}
	name := ""
	for n, id := range ids {
		if id == g.JigID {
			name = n
		}
	}
	if name == "" {
		return "", nil
	}
	info, err := s.JD.ProjectInfo(ctx, name)
	switch {
	case jigd.IsMissing(err):
		return "", nil
	case err != nil:
		return "", err
	case info.ProjectID != g.JigID:
		return textos.EntregaDRestoredReused.T(ctx), nil
	}
	if used, err := s.Q.ProjectHasJigID(ctx, g.JigID); err != nil {
		return "", err
	} else if used {
		return textos.EntregaDRestoredOtherRecord.T(ctx), nil
	}
	rows, err := s.Q.ListProjectsByJigdName(ctx, name)
	if err != nil {
		return "", err
	}
	for _, row := range rows { // una fila sin identificador anotado puede ser de este
		if row.JigdProjectID == nil && row.JigdDoubtMs == nil && accounts.SameJigPrint(row, accounts.JigPrint{ID: info.ProjectID, CreatedMs: info.CreatedUnixMs}) {
			return textos.EntregaDRestoredName.T(ctx), nil
		}
	}
	del, err := s.JD.ExpectProject(ctx, g.JigID)
	if err != nil {
		return "", err
	}
	if _, err := s.JD.ProjectDelete(del, name, name, "jighub"); err != nil && !jigd.IsMissing(err) && !jigd.ExpectedGone(err) {
		if jigd.DeleteRefusal(err) == "project_mismatch" {
			return textos.EntregaDRestoredChanged.T(ctx), nil
		}
		return "", err
	}
	codesearch.Forget(name)
	return "", nil
}
