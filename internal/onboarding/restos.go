package onboarding

// Un alta desde plantilla que no termina no puede dejar en jig un proyecto que nadie ve. Antes de pedirle a jig que escriba se
// apunta en la base (project_import_writes); el apunte se va al registrar el proyecto, en la misma transacción, o al comprobar
// que en jig no queda nada suyo. Si el alta acaba mal, se borra de jig al momento; si el proceso muere o jig no contesta, lo
// recoge el repaso. Solo se borra lo que ESE alta creó y nadie ha usado: ante la duda se queda apuntado, y su plaza sigue
// contando. Un apunte sin huella de árbol no se puede demostrar: se queda hasta que quien administra lo cierre (atascadas.go).

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
)

const (
	// undoTimeout es lo que puede tardar deshacer: jig respalda el proyecto antes de borrarlo y el pedido espera hasta 15 minutos.
	undoTimeout = 20 * time.Minute
	// writeSettle es cuánto se espera antes de dar por hecho que jig no llegó a escribir lo que no contestó.
	writeSettle = 15 * time.Minute
	// writeSkew es el desfase de relojes entre jig y la base que se admite antes de decir que un proyecto ya existía.
	writeSkew = 10 * time.Minute
	// sweepBudget es hasta cuándo un repaso empieza a deshacer otro: cada uno puede tardar undoTimeout y el trabajo tiene 30 minutos.
	sweepBudget = 5 * time.Minute
)

// keptByJig es por qué se queda un proyecto que jig se negó a borrar (jigd.DeleteRefusal). Lo ve quien administra.
var keptByJig = map[string]string{
	"head_moved":                    textos.EntregaCRestoCambio.En(idioma.ES),
	"pending":                       textos.EntregaCRestoEsperando.En(idioma.ES),
	"expect_head_needs_every_trunk": textos.EntregaCRestoOtrosTroncos.En(idioma.ES),
}

// sweepWrites deshace lo que dejaron altas que ya no van a seguir.
func (s *Service) sweepWrites(ctx context.Context) {
	ids, err := s.Q.ListDeadImportWrites(rls.Maintenance(ctx, "deshacer lo que un alta que no terminó dejó en jig")) // idioma: no (rls)
	if err != nil {
		slog.Warn("altas: no se pudo mirar lo que quedó escrito en jig", "error", err)
		return
	}
	start := s.now()
	for _, id := range ids { // las que no quepan quedan para el siguiente repaso: van primero
		if ctx.Err() != nil || s.now().Sub(start) >= sweepBudget {
			return
		}
		s.undoWrite(ctx, id)
	}
}

// undoWrite aparta un apunte (mientras dure, nadie más lo toca) y deshace lo que se pueda.
func (s *Service) undoWrite(ctx context.Context, id uuid.UUID) {
	// Es una tarea de jighub, no actúa por nadie, y cruza organizaciones: el nombre en jig no es de ninguna.
	ctx, cancel := context.WithTimeout(authz.AsSystem(rls.Maintenance(ctx, "deshacer lo que un alta que no terminó dejó en jig")), undoTimeout) // idioma: no (rls)
	defer cancel()
	w, err := s.Q.ClaimImportWrite(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return
	}
	if err != nil {
		slog.Warn("altas: no se pudo apartar lo apuntado", "apunte", id, "error", err)
		return
	}
	gone, why, err := s.removeWritten(ctx, w)
	if err != nil { // el detalle lleva rutas y direcciones del servidor: va al registro, no a la base
		slog.Warn("altas: no se pudo deshacer lo escrito en jig", "apunte", id, "error", err)
		gone, why = false, textos.EntregaCRestoSinComprobar.En(idioma.ES)
	}
	if !gone {
		slog.Warn("altas: queda en jig un proyecto sin registrar", "apunte", id, "proyecto", w.JigdProject, "motivo", why)
		if err := s.Q.ReleaseImportWrite(context.WithoutCancel(ctx), store.ReleaseImportWriteParams{ImportID: id, Kept: why}); err != nil {
			slog.Warn("altas: no se pudo soltar lo apuntado", "apunte", id, "error", err)
		}
		return
	}
	if err := s.Q.DropImportWrite(context.WithoutCancel(ctx), id); err != nil {
		slog.Warn("altas: no se pudo quitar lo apuntado", "apunte", id, "error", err)
	}
}

// removeWritten borra de jig lo que w dice que se escribió, si es de ese alta y nadie lo ha usado. gone: en jig no queda
// nada suyo sin registrar, así que el apunte sobra; si no, why dice por qué se queda.
func (s *Service) removeWritten(ctx context.Context, w store.ProjectImportWrite) (gone bool, why string, err error) {
	name := w.JigdProject
	// Registrado en jighub: tiene quien lo vea y lo borre.
	owners, err := s.Q.ListProjectsByJigdName(ctx, name)
	if err != nil {
		return false, "", err
	}
	if len(owners) > 0 {
		return true, "", nil
	}
	if taken, err := s.Q.ProjectNameTaken(ctx, name); err != nil {
		return false, "", err
	} else if taken {
		return false, textos.EntregaCRestoNombreEnUso.En(idioma.ES), nil
	}
	known := w.MadeID != "" || w.MadeMs != 0
	info, err := s.JD.ProjectInfo(ctx, name)
	switch {
	case jigd.IsMissing(err):
		if !known && s.now().Sub(w.RequestedAt.Time) < writeSettle {
			return false, textos.EntregaCRestoEscribiendo.En(idioma.ES), nil
		}
		return true, "", nil
	case err != nil:
		return false, "", err
	}
	if known {
		// Otro identificador u otra fecha de creación: lo que escribió ya no está y el nombre es de otro.
		if (w.MadeID != "" && info.ProjectID != "" && info.ProjectID != w.MadeID) || (w.MadeMs != 0 && info.CreatedUnixMs != w.MadeMs) {
			return true, "", nil
		}
	} else {
		if info.CreatedUnixMs < w.RequestedAt.Time.Add(-writeSkew).UnixMilli() { // existía antes de pedirlo
			return true, "", nil
		}
		tip, proven, err := s.proveWritten(ctx, w)
		if err != nil {
			return false, "", err
		}
		if !proven {
			return false, textos.EntregaCRestoNoSeSabe.En(idioma.ES), nil
		}
		// La ficha se vuelve a leer: pudo entrar un land mientras se demostraba, y se compara con la punta demostrada.
		fresh, err := s.JD.ProjectInfo(ctx, name)
		if err != nil {
			return false, "", err
		}
		if fresh.ProjectID != info.ProjectID || fresh.CreatedUnixMs != info.CreatedUnixMs {
			return false, textos.EntregaCRestoCambioMientras.En(idioma.ES), nil
		}
		info = fresh
		w.MadeTip = int64(tip)
		if err := s.Q.SetImportWriteMade(ctx, store.SetImportWriteMadeParams{ImportID: w.ImportID, MadeID: info.ProjectID, MadeMs: info.CreatedUnixMs, MadeTip: w.MadeTip}); err != nil {
			return false, "", err
		}
	}
	switch {
	case int64(info.Tip) != w.MadeTip:
		return false, textos.EntregaCRestoCambiosPosteriores.En(idioma.ES), nil
	case info.Public:
		return false, textos.EntregaCRestoPublico.En(idioma.ES), nil
	case len(info.Derivatives) > 0:
		return false, textos.EntregaCRestoDerivados.En(idioma.ES), nil
	}
	trunks, err := s.JD.Trunks(ctx, name)
	if err != nil {
		return false, "", err
	}
	if len(trunks.Trunks) > 1 {
		return false, textos.EntregaCRestoOtrosTroncos.En(idioma.ES), nil
	}
	// jig comprueba otra vez al borrar que es el mismo proyecto, que las puntas siguen siendo las que se dieron por propias y que
	// nada espera para entrar.
	heads := map[string]uint64{}
	for _, t := range trunks.Trunks {
		heads[t.Name] = uint64(w.MadeTip)
	}
	del, err := s.JD.ExpectDelete(ctx, info.ProjectID, heads)
	if err != nil {
		return false, "", err
	}
	if _, err := s.JD.ProjectDelete(del, name, name, "jighub"); err != nil && !jigd.IsMissing(err) {
		if jigd.BusyFolders(err) != nil {
			return false, textos.EntregaCRestoCarpetas.En(idioma.ES), nil
		}
		reason := jigd.DeleteRefusal(err)
		if reason == "project_mismatch" { // lo comprobado ya no está ahí: el siguiente repaso mira qué hay
			return false, textos.EntregaCRestoCambioMientras.En(idioma.ES), nil
		}
		if why := keptByJig[reason]; why != "" {
			return false, why, nil
		}
		return false, "", err
	}
	_ = audit.Record(ctx, s.Q, audit.Event{OrgID: &w.OrgID, Action: ActTemplateUndone, ResourceKind: "project", ResourceID: w.ImportID.String(),
		Detail: map[string]any{"proyecto_jig": name}})
	return true, "", nil
}

// proveWritten dice si el proyecto que hay en jig con ese nombre lo creó este alta, cuando no llegó a apuntarse cuál era, y
// hasta qué @N escribió: por la huella de su árbol. Sin huella no se puede saber.
func (s *Service) proveWritten(ctx context.Context, w store.ProjectImportWrite) (tip uint64, proven bool, err error) {
	if w.TreeDigest == "" {
		return 0, false, nil
	}
	return s.proveTemplateWrite(ctx, w)
}
