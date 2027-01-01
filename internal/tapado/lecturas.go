// Lo que la web y la API leen de lo guardado pasa por aquí. Una consulta nueva que devuelva motivo, tarea o un aviso se añade
// (lo exige TestNingunCanalSinTapado).

package tapado

import (
	"context"
	"reflect"

	"github.com/google/uuid"

	"jighub/internal/callado"
	"jighub/internal/recuerdo"
	"jighub/internal/store"
)

// Lleva *store.Queries entero: lo que no está en store.Querier sigue a mano.
type lecturas struct{ recuerdo.Queries }

// Lecturas es q tapando a quien no es miembro el motivo y la tarea de lo que lee, y a todos la bandeja de avisos. La bandeja,
// las menciones y su contador salen además sin lo de los proyectos silenciados (internal/callado).
func Lecturas(q *store.Queries) store.Querier { return lecturas{recuerdo.Queries{Queries: q}} }

func (l lecturas) AutoRequestLandsOf(ctx context.Context, arg store.AutoRequestLandsOfParams) ([]store.AutoRequestLandsOfRow, error) {
	v, err := l.Queries.AutoRequestLandsOf(ctx, arg)
	porMiembro(ctx, uuid.Nil, &v, "motive", "task") // cada fila dice de qué proyecto es
	return v, err
}

func (l lecturas) AutoRequestLands(ctx context.Context, arg store.AutoRequestLandsParams) ([]store.AutoRequestLandsRow, error) {
	v, err := l.Queries.AutoRequestLands(ctx, arg)
	porMiembro(ctx, arg.ProjectID, &v, "motive", "task")
	return v, err
}

func (l lecturas) CreateRequestUndo(ctx context.Context, arg store.CreateRequestUndoParams) (store.RequestUndo, error) {
	v, err := l.Queries.CreateRequestUndo(ctx, arg)
	porMiembro(ctx, arg.ProjectID, &v, "motive", "stoppedwhy")
	return v, err
}

func (l lecturas) AttemptLandsSince(ctx context.Context, arg store.AttemptLandsSinceParams) ([]store.AttemptLandsSinceRow, error) {
	v, err := l.Queries.AttemptLandsSince(ctx, arg)
	porMiembro(ctx, arg.ProjectID, &v, "motive")
	return v, err
}

func (l lecturas) AttemptNext(ctx context.Context, arg store.AttemptNextParams) ([]store.AttemptNextRow, error) {
	v, err := l.Queries.AttemptNext(ctx, arg)
	porMiembro(ctx, arg.ProjectID, &v, "motive")
	return v, err
}

func (l lecturas) AttemptObjections(ctx context.Context, arg store.AttemptObjectionsParams) ([]store.AttemptObjectionsRow, error) {
	v, err := l.Queries.AttemptObjections(ctx, arg)
	porMiembro(ctx, arg.ProjectID, &v, "body")
	return v, err
}

func (l lecturas) AttemptRejected(ctx context.Context, arg store.AttemptRejectedParams) ([]store.AttemptRejectedRow, error) {
	v, err := l.Queries.AttemptRejected(ctx, arg)
	porMiembro(ctx, arg.ProjectID, &v, "title")
	return v, err
}

func (l lecturas) AttemptReverts(ctx context.Context, arg store.AttemptRevertsParams) ([]store.AttemptRevertsRow, error) {
	v, err := l.Queries.AttemptReverts(ctx, arg)
	porMiembro(ctx, arg.ProjectID, &v, "motive", "task", "backmotive")
	return v, err
}

func (l lecturas) AttemptWords(ctx context.Context, arg store.AttemptWordsParams) ([]store.AttemptWordsRow, error) {
	v, err := l.Queries.AttemptWords(ctx, arg)
	porMiembro(ctx, arg.ProjectID, &v, "body")
	return v, err
}

func (l lecturas) DirHistory(ctx context.Context, arg store.DirHistoryParams) ([]store.DirHistoryRow, error) {
	v, err := l.Queries.DirHistory(ctx, arg)
	porMiembro(ctx, arg.ProjectID, &v, "motive", "task")
	return v, err
}

func (l lecturas) DirHistoryFiltered(ctx context.Context, arg store.DirHistoryFilteredParams) ([]store.DirHistoryFilteredRow, error) {
	v, err := l.Queries.DirHistoryFiltered(ctx, arg)
	porMiembro(ctx, arg.ProjectID, &v, "motive", "task")
	return v, err
}

func (l lecturas) ExportProjectReleases(ctx context.Context, arg store.ExportProjectReleasesParams) ([]store.Release, error) {
	v, err := l.Queries.ExportProjectReleases(ctx, arg)
	porMiembro(ctx, arg.ProjectID, &v, "summary")
	return v, err
}

func (l lecturas) FileHistory(ctx context.Context, arg store.FileHistoryParams) ([]store.FileHistoryRow, error) {
	v, err := l.Queries.FileHistory(ctx, arg)
	porMiembro(ctx, arg.ProjectID, &v, "motive", "task")
	return v, err
}

func (l lecturas) FileHistoryFiltered(ctx context.Context, arg store.FileHistoryFilteredParams) ([]store.FileHistoryFilteredRow, error) {
	v, err := l.Queries.FileHistoryFiltered(ctx, arg)
	porMiembro(ctx, arg.ProjectID, &v, "motive", "task")
	return v, err
}

func (l lecturas) GetHubEvent(ctx context.Context, id int64) (store.Event, error) {
	v, err := l.Queries.GetHubEvent(ctx, id)
	porMiembro(ctx, uuid.Nil, &v, "motive", "task", "title", "body", "data")
	return v, err
}

func (l lecturas) GetNotice(ctx context.Context, arg store.GetNoticeParams) (store.ConvNotice, error) {
	v, err := l.Queries.GetNotice(ctx, arg)
	Campos(&v, nil, "excerpt")
	return v, err
}

func (l lecturas) GetNotification(ctx context.Context, arg store.GetNotificationParams) (store.GetNotificationRow, error) {
	v, err := l.Queries.GetNotification(ctx, arg)
	Campos(&v, nil, "task", "title", "body", "detail")
	return v, err
}

func (l lecturas) GetRelease(ctx context.Context, arg store.GetReleaseParams) (store.Release, error) {
	v, err := l.Queries.GetRelease(ctx, arg)
	porMiembro(ctx, arg.ProjectID, &v, "summary")
	return v, err
}

func (l lecturas) GetRequestUndo(ctx context.Context, arg store.GetRequestUndoParams) (store.RequestUndo, error) {
	v, err := l.Queries.GetRequestUndo(ctx, arg)
	porMiembro(ctx, arg.ProjectID, &v, "motive", "stoppedwhy")
	return v, err
}

func (l lecturas) GetTrunkRecord(ctx context.Context, arg store.GetTrunkRecordParams) (store.TrunkIndex, error) {
	v, err := l.Queries.GetTrunkRecord(ctx, arg)
	porMiembro(ctx, arg.ProjectID, &v, "motive", "task")
	return v, err
}

func (l lecturas) GetTrunkRecords(ctx context.Context, arg store.GetTrunkRecordsParams) ([]store.TrunkIndex, error) {
	v, err := l.Queries.GetTrunkRecords(ctx, arg)
	porMiembro(ctx, arg.ProjectID, &v, "motive", "task")
	return v, err
}

func (l lecturas) LandsOfAuthorsIn(ctx context.Context, arg store.LandsOfAuthorsInParams) ([]store.LandsOfAuthorsInRow, error) {
	v, err := l.Queries.LandsOfAuthorsIn(ctx, arg)
	porMiembro(ctx, uuid.Nil, &v, "motive", "task")
	return v, err
}

func (l lecturas) ListEventsAfter(ctx context.Context, arg store.ListEventsAfterParams) ([]store.Event, error) {
	v, err := l.Queries.ListEventsAfter(ctx, arg)
	porMiembro(ctx, uuid.Nil, &v, "motive", "task", "title", "body", "data")
	return v, err
}

func (l lecturas) ListFeedEvents(ctx context.Context, arg store.ListFeedEventsParams) ([]store.Event, error) {
	v, err := l.Queries.ListFeedEvents(ctx, arg)
	porMiembro(ctx, arg.ProjectID, &v, "motive", "task", "title", "body", "data")
	return v, err
}

func (l lecturas) ListInbox(ctx context.Context, arg store.ListInboxParams) ([]store.ListInboxRow, error) {
	v, err := callado.List(ctx, l.Queries, arg.UserID, arg.MaxFilas, func(n int32) ([]store.ListInboxRow, error) {
		arg.MaxFilas = n
		return l.Queries.ListInbox(ctx, arg)
	}, func(r store.ListInboxRow) (*uuid.UUID, string) { return r.ProjectID, r.Kind })
	Campos(&v, nil, "task", "title", "body", "detail")
	return v, err
}

func (l lecturas) ListIssueLandLinks(ctx context.Context, arg store.ListIssueLandLinksParams) ([]store.ListIssueLandLinksRow, error) {
	v, err := l.Queries.ListIssueLandLinks(ctx, arg)
	porMiembro(ctx, uuid.Nil, &v, "motive", "task")
	return v, err
}

func (l lecturas) ListNoticesForUser(ctx context.Context, arg store.ListNoticesForUserParams) ([]store.ListNoticesForUserRow, error) {
	var user uuid.UUID
	if arg.RecipientUserID != nil {
		user = *arg.RecipientUserID
	}
	v, err := callado.List(ctx, l.Queries, user, arg.Limit, func(n int32) ([]store.ListNoticesForUserRow, error) {
		arg.Limit = n
		return l.Queries.ListNoticesForUser(ctx, arg)
	}, func(r store.ListNoticesForUserRow) (*uuid.UUID, string) { return &r.ProjectID, r.Kind })
	Campos(&v, nil, "excerpt")
	return v, err
}

func (l lecturas) ListNotificationsSince(ctx context.Context, arg store.ListNotificationsSinceParams) ([]store.ListNotificationsSinceRow, error) {
	v, err := callado.List(ctx, l.Queries, arg.UserID, arg.MaxRows, func(n int32) ([]store.ListNotificationsSinceRow, error) {
		arg.MaxRows = n
		return l.Queries.ListNotificationsSince(ctx, arg)
	}, func(r store.ListNotificationsSinceRow) (*uuid.UUID, string) { return r.ProjectID, r.Kind })
	Campos(&v, nil, "task", "title", "body", "detail")
	return v, err
}

func (l lecturas) ListNoticesSince(ctx context.Context, arg store.ListNoticesSinceParams) ([]store.ListNoticesSinceRow, error) {
	v, err := callado.List(ctx, l.Queries, arg.UserID, arg.MaxRows, func(n int32) ([]store.ListNoticesSinceRow, error) {
		arg.MaxRows = n
		return l.Queries.ListNoticesSince(ctx, arg)
	}, func(r store.ListNoticesSinceRow) (*uuid.UUID, string) { return &r.ProjectID, r.Kind })
	Campos(&v, nil, "excerpt")
	return v, err
}

func (l lecturas) PendingForBadge(ctx context.Context, arg store.PendingForBadgeParams) ([]store.PendingForBadgeRow, error) {
	return callado.Counts(arg.Tope, func(n int32) ([]store.PendingForBadgeRow, error) {
		arg.Tope = n
		return l.Queries.PendingForBadge(ctx, arg)
	})
}

func (l lecturas) ListProposalMotives(ctx context.Context, arg store.ListProposalMotivesParams) ([]store.ListProposalMotivesRow, error) {
	v, err := l.Queries.ListProposalMotives(ctx, arg)
	porMiembro(ctx, arg.ProjectID, &v, "motive", "task")
	return v, err
}

func (l lecturas) ListRecentByAgent(ctx context.Context, arg store.ListRecentByAgentParams) ([]store.TrunkIndex, error) {
	v, err := l.Queries.ListRecentByAgent(ctx, arg)
	porMiembro(ctx, arg.ProjectID, &v, "motive", "task")
	return v, err
}

func (l lecturas) ListRecentTrunk(ctx context.Context, arg store.ListRecentTrunkParams) ([]store.TrunkIndex, error) {
	v, err := l.Queries.ListRecentTrunk(ctx, arg)
	porMiembro(ctx, arg.ProjectID, &v, "motive", "task")
	return v, err
}

func (l lecturas) ListReleases(ctx context.Context, arg store.ListReleasesParams) ([]store.Release, error) {
	v, err := l.Queries.ListReleases(ctx, arg)
	porMiembro(ctx, arg.ProjectID, &v, "summary")
	return v, err
}

func (l lecturas) ListReleasesNewest(ctx context.Context, arg store.ListReleasesNewestParams) ([]store.Release, error) {
	v, err := l.Queries.ListReleasesNewest(ctx, arg)
	porMiembro(ctx, arg.ProjectID, &v, "summary")
	return v, err
}

func (l lecturas) ListRequestUndos(ctx context.Context, projectID uuid.UUID) ([]store.RequestUndo, error) {
	v, err := l.Queries.ListRequestUndos(ctx, projectID)
	porMiembro(ctx, projectID, &v, "motive", "stoppedwhy")
	return v, err
}

func (l lecturas) ListRevertMotives(ctx context.Context, arg store.ListRevertMotivesParams) ([]store.ListRevertMotivesRow, error) {
	v, err := l.Queries.ListRevertMotives(ctx, arg)
	porMiembro(ctx, arg.ProjectID, &v, "motive", "task")
	return v, err
}

func (l lecturas) ListSavedInbox(ctx context.Context, userID uuid.UUID) ([]store.ListSavedInboxRow, error) {
	v, err := l.Queries.ListSavedInbox(ctx, userID)
	Campos(&v, nil, "task", "title", "body", "detail")
	return v, err
}

func (l lecturas) ListSavedNotices(ctx context.Context, recipientUserID *uuid.UUID) ([]store.ListSavedNoticesRow, error) {
	v, err := l.Queries.ListSavedNotices(ctx, recipientUserID)
	Campos(&v, nil, "excerpt")
	return v, err
}

func (l lecturas) ListTrunk(ctx context.Context, arg store.ListTrunkParams) ([]store.TrunkIndex, error) {
	v, err := l.Queries.ListTrunk(ctx, arg)
	porMiembro(ctx, arg.ProjectID, &v, "motive", "task")
	return v, err
}

func (l lecturas) ListTrunkBetween(ctx context.Context, arg store.ListTrunkBetweenParams) ([]store.TrunkIndex, error) {
	v, err := l.Queries.ListTrunkBetween(ctx, arg)
	porMiembro(ctx, arg.ProjectID, &v, "motive", "task")
	return v, err
}

func (l lecturas) ListTrunkByAgent(ctx context.Context, arg store.ListTrunkByAgentParams) ([]store.TrunkIndex, error) {
	v, err := l.Queries.ListTrunkByAgent(ctx, arg)
	porMiembro(ctx, arg.ProjectID, &v, "motive", "task")
	return v, err
}

func (l lecturas) ListTrunkByAgentTask(ctx context.Context, arg store.ListTrunkByAgentTaskParams) ([]store.TrunkIndex, error) {
	v, err := l.Queries.ListTrunkByAgentTask(ctx, arg)
	porMiembro(ctx, arg.ProjectID, &v, "motive", "task")
	return v, err
}

func (l lecturas) ListTrunkByTask(ctx context.Context, arg store.ListTrunkByTaskParams) ([]store.TrunkIndex, error) {
	v, err := l.Queries.ListTrunkByTask(ctx, arg)
	porMiembro(ctx, arg.ProjectID, &v, "motive", "task")
	return v, err
}

func (l lecturas) ListTrunkByTxs(ctx context.Context, arg store.ListTrunkByTxsParams) ([]store.TrunkIndex, error) {
	v, err := l.Queries.ListTrunkByTxs(ctx, arg)
	porMiembro(ctx, arg.ProjectID, &v, "motive", "task")
	return v, err
}

func (l lecturas) ListTrunkRange(ctx context.Context, arg store.ListTrunkRangeParams) ([]store.TrunkIndex, error) {
	v, err := l.Queries.ListTrunkRange(ctx, arg)
	porMiembro(ctx, arg.ProjectID, &v, "motive", "task")
	return v, err
}

func (l lecturas) ListTrunkTasks(ctx context.Context, projectID uuid.UUID) ([]store.ListTrunkTasksRow, error) {
	v, err := l.Queries.ListTrunkTasks(ctx, projectID)
	porMiembro(ctx, projectID, &v, "motive", "task")
	return v, err
}

func (l lecturas) OpenRequestUndo(ctx context.Context, arg store.OpenRequestUndoParams) (store.RequestUndo, error) {
	v, err := l.Queries.OpenRequestUndo(ctx, arg)
	porMiembro(ctx, arg.ProjectID, &v, "motive", "stoppedwhy")
	return v, err
}

func (l lecturas) PaletteChangesAt(ctx context.Context, arg store.PaletteChangesAtParams) ([]store.PaletteChangesAtRow, error) {
	v, err := l.Queries.PaletteChangesAt(ctx, arg)
	porMiembro(ctx, uuid.Nil, &v, "motive", "task")
	return v, err
}

func (l lecturas) PaletteRecentChanges(ctx context.Context, arg store.PaletteRecentChangesParams) ([]store.PaletteRecentChangesRow, error) {
	v, err := l.Queries.PaletteRecentChanges(ctx, arg)
	porMiembro(ctx, arg.ProjectID, &v, "motive", "task")
	return v, err
}

func (l lecturas) PedidoLinks(ctx context.Context, arg store.PedidoLinksParams) ([]store.PedidoLinksRow, error) {
	v, err := l.Queries.PedidoLinks(ctx, arg)
	porMiembro(ctx, uuid.Nil, &v, "motive", "task")
	return v, err
}

func (l lecturas) PreviousRelease(ctx context.Context, arg store.PreviousReleaseParams) (store.Release, error) {
	v, err := l.Queries.PreviousRelease(ctx, arg)
	porMiembro(ctx, arg.ProjectID, &v, "summary")
	return v, err
}

// El informe de un agente enseña lo suyo a él y a quien responde por él aunque no sean miembros del proyecto.
func (l lecturas) ReportAgentChanges(ctx context.Context, arg store.ReportAgentChangesParams) ([]store.ReportAgentChangesRow, error) {
	v, err := l.Queries.ReportAgentChanges(ctx, arg)
	porMiembro(ctx, arg.ProjectID, &v, "motive")
	return v, err
}

func (l lecturas) ReportAgentReverts(ctx context.Context, arg store.ReportAgentRevertsParams) ([]store.ReportAgentRevertsRow, error) {
	v, err := l.Queries.ReportAgentReverts(ctx, arg)
	porMiembro(ctx, arg.ProjectID, &v, "motive", "why")
	return v, err
}

func (l lecturas) SearchChanges(ctx context.Context, arg store.SearchChangesParams) ([]store.TrunkIndex, error) {
	v, err := l.Queries.SearchChanges(ctx, arg)
	porMiembro(ctx, arg.ProjectID, &v, "motive", "task")
	return v, err
}

func (l lecturas) TrunkRange(ctx context.Context, arg store.TrunkRangeParams) ([]store.TrunkIndex, error) {
	v, err := l.Queries.TrunkRange(ctx, arg)
	porMiembro(ctx, arg.ProjectID, &v, "motive", "task")
	return v, err
}

func (l lecturas) ZoomCambios(ctx context.Context, arg store.ZoomCambiosParams) ([]store.ZoomCambiosRow, error) {
	v, err := l.Queries.ZoomCambios(ctx, arg)
	porMiembro(ctx, arg.ProjectID, &v, "motive", "task")
	return v, err
}

// porMiembro tapa en v, una fila o una lista, si quien lee no es miembro. La fila dice su proyecto; si no lo trae, es project.
func porMiembro[T any](ctx context.Context, project uuid.UUID, v *T, nombres ...string) {
	filas := reflect.ValueOf(v).Elem()
	n := 1
	if filas.Kind() == reflect.Slice {
		n = filas.Len()
	}
	sabido := map[uuid.UUID]bool{}
	for i := range n {
		fila := filas
		if filas.Kind() == reflect.Slice {
			fila = filas.Index(i)
		}
		id := project
		if f := fila.FieldByName("ProjectID"); f.IsValid() {
			switch p := f.Interface().(type) {
			case uuid.UUID:
				id = p
			case *uuid.UUID:
				if p != nil {
					id = *p
				}
			}
		}
		Campos(fila.Addr().Interface(), func() bool {
			fuera, ya := sabido[id]
			if !ya {
				fuera = deFuera(ctx, id)
				sabido[id] = fuera
			}
			return fuera
		}, nombres...)
	}
}
