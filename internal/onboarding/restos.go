package onboarding

// Una importación que no termina no puede dejar en jig un proyecto que nadie ve. Antes de pedirle a jig que escriba se apunta en
// la base (project_import_writes); el apunte se va al registrar el proyecto, en la misma transacción, o al comprobar que en jig no
// queda nada suyo. Si la importación acaba mal, se borra de jig al momento; si el proceso muere o jig no contesta, lo recoge el
// repaso. Solo se borra lo que ESA importación creó y nadie ha usado: ante la duda se queda apuntado, y su plaza sigue contando.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/filtro"
	"jighub/internal/gitsandbox"
	"jighub/internal/jigd"
	"jighub/internal/motivo"
	"jighub/internal/rls"
	"jighub/internal/store"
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

// keptByJig es por qué se queda un proyecto que jig se negó a borrar (jigd.DeleteRefusal). Se le dice a quien importó.
var keptByJig = map[string]string{
	"head_moved":                    "cambió en jig después de comprobarlo",
	"pending":                       "tiene cambios esperando para entrar",
	"expect_head_needs_every_trunk": "tiene otros troncos",
}

// noteOnce anota lo que el repaso puede volver a encontrar, si la bitácora (log) no lo dice ya.
func (s *Service) noteOnce(ctx context.Context, id uuid.UUID, log []byte, format string, a ...any) {
	text := motivo.Limpio(fmt.Sprintf(format, a...))
	var lines []logLine
	_ = json.Unmarshal(log, &lines)
	if !slices.ContainsFunc(lines, func(l logLine) bool { return l.Text == text }) {
		s.note(ctx, id, "%s", text)
	}
}

// writeRequest es el `id` del pedido a jig: el mismo en todos los reintentos y otro si, deshecho lo anterior, se vuelve a escribir.
func writeRequest(w store.ProjectImportWrite) string {
	return fmt.Sprintf("import-%s-%d", w.ImportID, w.RequestedAt.Time.UnixMicro())
}

// noteWrite apunta que se va a pedir a jig el proyecto de imp. fresh: es la primera vez, así que jig todavía no escribió nada por
// esta importación. Un nombre que jig ya tiene y no es suyo no se apunta: nunca se deshará lo que no creó.
func (s *Service) noteWrite(ctx context.Context, imp store.ProjectImport, dir, branch string) (w store.ProjectImportWrite, fresh bool, err error) {
	w, err = s.Q.GetImportWrite(ctx, imp.ID)
	if !errors.Is(err, pgx.ErrNoRows) {
		return w, false, err
	}
	switch _, err = s.JD.ProjectInfo(ctx, imp.JigdProject); {
	case err == nil:
		_, mine, err := s.ours(ctx, imp, dir, branch)
		if err != nil {
			slog.Warn("importar: no se pudo comprobar de quién es el proyecto de jig", "importación", imp.ID, "error", err)
			return w, false, &Failure{Code: CodeJigd, Msg: "No se pudo comprobar si el proyecto es el de esta importación. Inténtalo de nuevo en un momento."}
		}
		if !mine {
			return w, false, &Failure{Code: CodeJigd, Permanent: true, Msg: "No se importó: " + jigNameConflict(imp.JigdProject).Error()}
		}
	case !jigd.IsMissing(err):
		return w, false, jigdFailure(err)
	default:
		fresh = true
	}
	w, err = s.Q.NoteImportWrite(ctx, store.NoteImportWriteParams{ImportID: imp.ID, OrgID: imp.OrgID, JigdProject: imp.JigdProject})
	return w, fresh, err
}

// noteMade apunta cuál es el proyecto que jig creó y hasta dónde llegaba: tip es la punta que escribió o la que `ours` comprobó,
// nunca la que haya ahora, que puede traer lo de otro. Si no se puede, queda
// sin identificar y al deshacer habrá que demostrar que es suyo.
func (s *Service) noteMade(ctx context.Context, imp store.ProjectImport, tip uint64) {
	info, err := s.JD.ProjectInfo(ctx, imp.JigdProject)
	if err == nil {
		err = s.Q.SetImportWriteMade(ctx, store.SetImportWriteMadeParams{ImportID: imp.ID, MadeID: info.ProjectID, MadeMs: info.CreatedUnixMs, MadeTip: int64(tip)})
	}
	if err != nil {
		slog.Warn("importar: no se pudo apuntar qué proyecto creó jig", "importación", imp.ID, "error", err)
	}
}

// forgetRefused quita el apunte cuando jig rechazó el pedido y no tiene el proyecto. Una petición sin respuesta no es un rechazo.
func (s *Service) forgetRefused(ctx context.Context, imp store.ProjectImport, refusal error) {
	var je *jigd.Error
	_, filtered := filtro.Refusal(refusal)
	if !filtered {
		if !errors.As(refusal, &je) || je.NotJig {
			return
		}
		switch je.Code {
		case "InvalidArgument", "BlockedPath", "CaseCollision", "QuotaExceeded", "DiskFull":
		default:
			return
		}
	}
	// El puesto de disco lleno ni llega a preguntarle a jig: puede seguir escribiendo lo de un intento anterior.
	if st, err := s.JD.ImportStatus(ctx, imp.JigdProject); err != nil && !jigd.IsMissing(err) || err == nil && st.State == "importing" {
		return
	}
	if _, err := s.JD.ProjectInfo(ctx, imp.JigdProject); !jigd.IsMissing(err) {
		return
	}
	if err := s.Q.DropImportWrite(ctx, imp.ID); err != nil {
		slog.Warn("importar: no se pudo quitar lo apuntado", "importación", imp.ID, "error", err)
	}
}

// settle deshace, si la importación acabó mal, lo que quedó escrito en jig. Con la importación viva o registrada no hace nada.
func (s *Service) settle(ctx context.Context, id uuid.UUID) {
	if _, err := s.Q.GetImportWrite(ctx, id); err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			slog.Warn("importar: no se pudo mirar lo apuntado", "importación", id, "error", err)
		}
		return
	}
	s.undoWrite(ctx, id)
}

// sweepWrites deshace lo que dejaron importaciones que ya no van a seguir.
func (s *Service) sweepWrites(ctx context.Context) {
	ids, err := s.Q.ListDeadImportWrites(rls.Maintenance(ctx, "importar: deshacer lo que una importación que no terminó dejó en jig"))
	if err != nil {
		slog.Warn("importar: no se pudo mirar lo que quedó escrito en jig", "error", err)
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

// undoWrite aparta un apunte (con la importación parada: nadie puede reanudarla a la vez) y deshace lo que se pueda.
func (s *Service) undoWrite(ctx context.Context, id uuid.UUID) {
	// Es una tarea de jighub, no actúa por nadie, y cruza organizaciones: el nombre en jig no es de ninguna.
	ctx, cancel := context.WithTimeout(authz.AsSystem(rls.Maintenance(ctx, "importar: deshacer lo que una importación que no terminó dejó en jig")), undoTimeout)
	defer cancel()
	var w store.ProjectImportWrite
	claimed := false
	err := s.tx(ctx, nil, func(q *store.Queries) error {
		state, err := q.LockImportState(ctx, id)
		switch {
		case errors.Is(err, pgx.ErrNoRows): // la importación ya no existe
		case err != nil:
			return err
		case Live(state) || state == StAwaitingKey || state == StDone:
			return nil
		}
		w, err = q.ClaimImportWrite(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		claimed = err == nil
		return err
	})
	if err != nil {
		slog.Warn("importar: no se pudo apartar lo apuntado", "importación", id, "error", err)
		return
	}
	if !claimed {
		return
	}
	gone, why, err := s.removeWritten(ctx, w)
	if err != nil { // el detalle lleva rutas y direcciones del servidor: va al registro, no a la base
		slog.Warn("importar: no se pudo deshacer lo escrito en jig", "importación", id, "error", err)
		gone, why = false, "no se pudo comprobar o borrar: el detalle está en el registro"
	}
	if !gone {
		slog.Warn("importar: queda en jig un proyecto sin registrar", "importación", id, "proyecto", w.JigdProject, "motivo", why)
		if err := s.Q.ReleaseImportWrite(context.WithoutCancel(ctx), store.ReleaseImportWriteParams{ImportID: id, Kept: why}); err != nil {
			slog.Warn("importar: no se pudo soltar lo apuntado", "importación", id, "error", err)
		}
		return
	}
	if err := s.tx(context.WithoutCancel(ctx), nil, func(q *store.Queries) error {
		if err := q.ForgetImportJigdDone(ctx, id); err != nil {
			return err
		}
		return q.DropImportWrite(ctx, id)
	}); err != nil {
		slog.Warn("importar: no se pudo quitar lo apuntado", "importación", id, "error", err)
	}
}

// removeWritten borra de jig lo que w dice que se escribió, si es de esa importación y nadie lo ha usado. gone: en jig no queda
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
		return false, "otra importación o creación está usando el nombre", nil
	}
	if st, err := s.JD.ImportStatus(ctx, name); err != nil && !jigd.IsMissing(err) {
		return false, "", err
	} else if err == nil && st.State == "importing" {
		return false, "jig todavía está escribiendo", nil
	}
	known := w.MadeID != "" || w.MadeMs != 0
	info, err := s.JD.ProjectInfo(ctx, name)
	switch {
	case jigd.IsMissing(err):
		if !known && s.now().Sub(w.RequestedAt.Time) < writeSettle {
			return false, "jig puede estar todavía escribiendo", nil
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
			return false, "no se sabe si lo creó esta importación", nil
		}
		// La ficha se vuelve a leer: pudo entrar un land mientras se demostraba, y se compara con la punta demostrada.
		fresh, err := s.JD.ProjectInfo(ctx, name)
		if err != nil {
			return false, "", err
		}
		if fresh.ProjectID != info.ProjectID || fresh.CreatedUnixMs != info.CreatedUnixMs {
			return false, "el proyecto cambió mientras se comprobaba", nil
		}
		info = fresh
		w.MadeTip = int64(tip)
		if err := s.Q.SetImportWriteMade(ctx, store.SetImportWriteMadeParams{ImportID: w.ImportID, MadeID: info.ProjectID, MadeMs: info.CreatedUnixMs, MadeTip: w.MadeTip}); err != nil {
			return false, "", err
		}
	}
	switch {
	case int64(info.Tip) != w.MadeTip:
		return false, "tiene cambios posteriores a la importación", nil
	case info.Public:
		return false, "es público", nil
	case len(info.Derivatives) > 0:
		return false, "tiene derivados", nil
	}
	trunks, err := s.JD.Trunks(ctx, name)
	if err != nil {
		return false, "", err
	}
	if len(trunks.Trunks) > 1 {
		return false, "tiene otros troncos", nil
	}
	imp, err := s.Q.GetImport(ctx, w.ImportID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return false, "", err
	}
	written := err == nil && imp.JigdDoneAt.Valid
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
	// Antes de borrar: si el proceso muere justo después, reanudar no puede dar por escrito lo que ya no está.
	if err := s.Q.ForgetImportJigdDone(ctx, w.ImportID); err != nil {
		return false, "", err
	}
	if _, err := s.JD.ProjectDelete(del, name, name, "jighub"); err != nil && !jigd.IsMissing(err) {
		if written {
			s.stillWritten(ctx, w, info, err)
		}
		if jigd.BusyFolders(err) != nil {
			return false, "tiene carpetas ocupadas", nil
		}
		reason := jigd.DeleteRefusal(err)
		if reason == "project_mismatch" { // lo comprobado ya no está ahí: el siguiente repaso mira qué hay
			return false, "el proyecto cambió mientras se comprobaba", nil
		}
		if why := keptByJig[reason]; why != "" {
			s.noteOnce(ctx, w.ImportID, imp.Log, "No se borró lo que la importación dejó escrito en jig: el proyecto «%s» %s. Sigue ahí y ocupa su plaza; avisa a quien administra el servidor.", name, why)
			return false, why, nil
		}
		return false, "", err
	}
	action, kind := ActImportUndone, "import"
	if w.TreeDigest != "" { // lo apuntó un alta desde plantilla, no una importación
		action, kind = ActTemplateUndone, "project"
	}
	_ = audit.Record(ctx, s.Q, audit.Event{OrgID: &w.OrgID, Action: action, ResourceKind: kind, ResourceID: w.ImportID.String(),
		Detail: map[string]any{"proyecto_jig": name}})
	s.note(ctx, w.ImportID, "Se borró lo que la importación había dejado escrito en jig")
	return true, "", nil
}

// stillWritten repone que jig ya tiene el proyecto cuando contestó que no lo borra y ahí sigue. Sin respuesta no se sabe: puede
// estar borrándolo todavía.
func (s *Service) stillWritten(ctx context.Context, w store.ProjectImportWrite, had jigd.Info, refusal error) {
	var je *jigd.Error
	if !errors.As(refusal, &je) || je.NotJig {
		return
	}
	info, err := s.JD.ProjectInfo(ctx, w.JigdProject)
	if err != nil || info.ProjectID != had.ProjectID || info.CreatedUnixMs != had.CreatedUnixMs {
		return
	}
	if err := s.Q.SetImportJigdDone(context.WithoutCancel(ctx), w.ImportID); err != nil {
		slog.Warn("importar: no se pudo reponer que jig ya tiene el proyecto", "importación", w.ImportID, "error", err)
	}
}

// proveWritten dice si el proyecto que hay en jig con ese nombre lo creó esta importación, cuando no llegó a apuntarse cuál era,
// y hasta qué @N escribió. Con historia, por la confirmación de su punta; sin ella, jig repite su respuesta al mismo `id` solo si
// lo escribió este pedido. Sin el clon no se puede saber. Lo que viene de una plantilla, por la huella de su árbol.
func (s *Service) proveWritten(ctx context.Context, w store.ProjectImportWrite) (tip uint64, proven bool, err error) {
	if w.TreeDigest != "" {
		return s.proveTemplateWrite(ctx, w)
	}
	imp, err := s.Q.GetImport(ctx, w.ImportID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	dir := s.repoDir(imp.ID)
	if imp.DefaultBranch == "" || !CloneDone(dir) {
		return 0, false, nil
	}
	if imp.History {
		return s.ours(ctx, imp, dir, imp.DefaultBranch)
	}
	if err := gitsandbox.CheckRepo(dir); err != nil {
		return 0, false, err
	}
	res, err := s.JD.GitImport(jigd.WithRequestID(jigd.WithImport(ctx, imp.ID), writeRequest(w)), w.JigdProject, dir, imp.DefaultBranch, false)
	if jigd.IsConflict(err) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return max(res.Tx, 1), true, nil
}
