package issues

// «Lo que te dejó»: al terminar, el agente deja en su pedido un texto, una tabla, una captura o un archivo. El pedido no
// tiene tabla propia, así que cada cosa se ancla al número de un issue o a un @N; al leer un pedido sale todo lo anclado a
// cualquiera de sus tareas o cambios, y por eso no se pierde cuando el pedido crece.
//
// Lo ve quien puede ver el proyecto: quien llama comprueba antes que puede leerlo (y, para escribir, que puede cambiarlo).

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/nombres"
	"jighub/internal/store"
	"jighub/internal/tapado"
)

// Topes de lo dejado. Se cambian aquí; todo cuenta además en el espacio del dueño del proyecto.
const (
	MaxLeftFileBytes = 5 << 20  // por archivo
	MaxLeftFiles     = 20       // archivos por pedido
	MaxLeftBytes     = 25 << 20 // suma de los actuales de un pedido
	MaxLeftName      = 128
	maxLeftVersions  = 20 // versiones que se guardan de cada archivo
)

// Cómo se enseña cada archivo. Solo el Markdown y las imágenes se ven en la página; lo demás se descarga.
const (
	LeftMarkdown = "markdown"
	LeftImage    = "image"
	LeftDownload = "download"
)

// ErrLeftForbidden: solo lo quita quien lo dejó o quien mantiene el proyecto.
var ErrLeftForbidden = errors.New("lo quita quien lo dejó o quien mantiene el proyecto")

// LeftInvalid es un archivo que no se puede guardar; el texto dice por qué.
type LeftInvalid string

func (e LeftInvalid) Error() string { return string(e) }

// Room reserva el espacio del dueño mientras se guarda (espacio.Service).
type Room interface {
	ReserveStorage(ctx context.Context, q store.Querier, org uuid.UUID, add int64, insert func(context.Context, store.Querier) error) error
}

// LeftRef dice en qué pedido: el de un issue (Issue) o el automático que tiene un @N (Change).
type LeftRef struct {
	Issue  int
	Change uint64
}

// LeftBy es quien deja o quita.
type LeftBy struct {
	ID    uuid.UUID // la cuenta que actúa
	Owner uuid.UUID // la persona que responde: ella misma, o la responsable del agente
	Name  string
	Agent bool
}

// LeftFile es un archivo dejado en un pedido.
type LeftFile struct {
	ID        uuid.UUID
	Issue     int    // cero si se ancló a un @N
	Change    uint64 // cero si se ancló a un issue
	Name      string
	Rev       int
	Bytes     int64
	By        string
	Agent     bool
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Kind dice cómo se enseña, por el nombre; el contenido de una imagen se vuelve a comprobar antes de servirla.
func (f LeftFile) Kind() string {
	switch strings.ToLower(path.Ext(f.Name)) {
	case ".md", ".markdown":
		return LeftMarkdown
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		return LeftImage
	}
	return LeftDownload
}

// LeftImageType es el tipo de una imagen que se puede enseñar en la página; "" si el contenido no lo es. Manda el contenido,
// no el nombre: así un SVG o un HTML llamado .png solo se descarga.
func LeftImageType(data []byte) string {
	switch t := http.DetectContentType(data); t {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return t
	}
	return ""
}

func leftFile(r store.RequestFile) LeftFile {
	f := LeftFile{ID: r.ID, Name: r.Name, Rev: int(r.Rev), Bytes: r.Bytes, By: r.CreatedByName, Agent: r.Agent,
		CreatedAt: r.CreatedAt.Time, UpdatedAt: r.UpdatedAt.Time}
	if r.IssueNumber != nil {
		f.Issue = int(*r.IssueNumber)
	}
	if r.ChangeTx != nil {
		f.Change = uint64(*r.ChangeTx)
	}
	return f
}

// cleanLeftName deja el nombre sin carpetas y rechaza lo que no se puede enseñar.
func cleanLeftName(raw string) (string, error) {
	if !utf8.ValidString(raw) {
		return "", LeftInvalid("name: el nombre no es texto válido.")
	}
	name := strings.TrimSpace(path.Base(strings.ReplaceAll(raw, `\`, "/")))
	switch {
	case name == "" || name == "." || name == ".." || name == "/":
		return "", LeftInvalid("name: falta el nombre del archivo.")
	case nombres.Hidden(name):
		return "", LeftInvalid("name: el nombre lleva caracteres invisibles.")
	case utf8.RuneCountInString(name) > MaxLeftName:
		return "", LeftInvalid("name: el nombre es demasiado largo (128 como mucho).")
	}
	return name, nil
}

// leftAnchors son los issues y los @N del pedido que dice ref: todo lo anclado a cualquiera de ellos es suyo.
func (s *Service) leftAnchors(ctx context.Context, p conv.Project, ref LeftRef) (numbers []int32, txs []int64, err error) {
	numbers, txs = []int32{}, []int64{}
	if ref.Issue > 0 {
		x, err := s.PedidoChanges(ctx, p, ref.Issue)
		if err != nil {
			return nil, nil, err
		}
		numbers, txs = issueAnchors(p, ref.Issue, x)
		return numbers, txs, nil
	}
	ok, err := s.q.RequestLandExists(ctx, store.RequestLandExistsParams{ProjectID: p.ID, Tx: int64(ref.Change)})
	if err != nil {
		return nil, nil, err
	}
	if !ok {
		return nil, nil, ErrNotFound
	}
	rows, err := s.q.AutoRequestLands(ctx, store.AutoRequestLandsParams{ProjectID: p.ID, MaxRows: autoRequestWindow})
	if err != nil {
		return nil, nil, err
	}
	slices.Reverse(rows)
	for _, g := range groupLands(p, rows) {
		if slices.ContainsFunc(g.Changes, func(c PedidoChange) bool { return c.Tx == ref.Change }) {
			for _, c := range g.Changes {
				txs = append(txs, int64(c.Tx))
			}
			return numbers, txs, nil
		}
	}
	return numbers, []int64{int64(ref.Change)}, nil // más viejo que la ventana: solo lo suyo
}

// issueAnchors son las anclas en p del pedido ya leído del issue number.
func issueAnchors(p conv.Project, number int, x PedidoChanges) (numbers []int32, txs []int64) {
	numbers, txs = []int32{int32(number)}, []int64{}
	for _, n := range x.Tree.Flat() {
		if n.ProjectID == p.ID {
			numbers = append(numbers, int32(n.Number))
		}
	}
	for _, c := range x.Changes {
		if c.Project.ID == p.ID {
			txs = append(txs, int64(c.Tx))
		}
	}
	return numbers, txs
}

// Left es lo dejado en un pedido, del más antiguo al más nuevo.
func (s *Service) Left(ctx context.Context, p conv.Project, ref LeftRef) ([]LeftFile, error) {
	numbers, txs, err := s.leftAnchors(ctx, p, ref)
	if err != nil {
		return nil, err
	}
	return s.leftAt(ctx, p, numbers, txs)
}

// LeftOf es Left para el pedido del issue number cuando ya se leyó (x): no lo vuelve a leer.
func (s *Service) LeftOf(ctx context.Context, p conv.Project, number int, x PedidoChanges) ([]LeftFile, error) {
	numbers, txs := issueAnchors(p, number, x)
	return s.leftAt(ctx, p, numbers, txs)
}

// LeftOnChanges es lo anclado a cualquiera de esos @N, en una sola consulta: quien llama lo reparte por pedido.
func (s *Service) LeftOnChanges(ctx context.Context, p conv.Project, txs []int64) ([]LeftFile, error) {
	if len(txs) == 0 {
		return []LeftFile{}, nil
	}
	return s.leftAt(ctx, p, []int32{}, txs)
}

func (s *Service) leftAt(ctx context.Context, p conv.Project, numbers []int32, txs []int64) ([]LeftFile, error) {
	rows, err := s.q.ListRequestFiles(ctx, store.ListRequestFilesParams{ProjectID: p.ID, Numbers: numbers, Txs: txs})
	if err != nil {
		return nil, err
	}
	out := make([]LeftFile, 0, len(rows))
	for _, r := range rows {
		f := leftFile(r)
		f.Name = tapado.Para(ctx, p.ID, f.Name) // la lista es para enseñarla
		out = append(out, f)
	}
	return out, nil
}

// Leave deja un archivo en un pedido. Con el nombre de uno que ya está en él, guarda una versión nueva de ese.
func (s *Service) Leave(ctx context.Context, p conv.Project, by LeftBy, ref LeftRef, rawName string, data []byte) (LeftFile, error) {
	var out LeftFile
	name, err := cleanLeftName(rawName)
	if err != nil {
		return out, err
	}
	switch {
	case len(data) == 0:
		return out, LeftInvalid("content: el archivo está vacío.")
	case len(data) > MaxLeftFileBytes:
		return out, LeftInvalid("content: cada archivo puede medir 5 MB como mucho.")
	}
	numbers, txs, err := s.leftAnchors(ctx, p, ref)
	if err != nil {
		return out, err
	}
	old, err := s.q.FindRequestFile(ctx, store.FindRequestFileParams{ProjectID: p.ID, Name: name, Numbers: numbers, Txs: txs})
	found := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return out, err
	}
	use, err := s.q.CountRequestFiles(ctx, store.CountRequestFilesParams{ProjectID: p.ID, OtherThan: old.ID, Numbers: numbers, Txs: txs})
	if err != nil {
		return out, err
	}
	switch {
	case int(use.Files) >= MaxLeftFiles:
		return out, LeftInvalid("este pedido ya tiene 20 archivos: quita alguno.")
	case use.Bytes+int64(len(data)) > MaxLeftBytes:
		return out, LeftInvalid("lo dejado en este pedido pasaría de 25 MB: quita algo.")
	}
	insert := func(ctx context.Context, q store.Querier) error {
		var row store.RequestFile
		var err error
		if found {
			row, err = q.ReviseRequestFile(ctx, store.ReviseRequestFileParams{ProjectID: p.ID, ID: old.ID, Bytes: int64(len(data))})
		} else {
			in := store.InsertRequestFileParams{ProjectID: p.ID, Name: name, Bytes: int64(len(data)), CreatedBy: &by.ID,
				OwnerID: &by.Owner, CreatedByName: by.Name, Agent: by.Agent}
			if ref.Issue > 0 {
				n := int32(ref.Issue)
				in.IssueNumber = &n
			} else {
				tx := int64(ref.Change)
				in.ChangeTx = &tx
			}
			row, err = q.InsertRequestFile(ctx, in)
		}
		if err != nil {
			return err
		}
		out = leftFile(row)
		if err := q.InsertRequestFileVersion(ctx, store.InsertRequestFileVersionParams{FileID: row.ID, ProjectID: p.ID, Rev: row.Rev,
			Data: data, ByID: &by.ID, ByName: by.Name}); err != nil {
			return err
		}
		return q.TrimRequestFileVersions(ctx, store.TrimRequestFileVersionsParams{ProjectID: p.ID, FileID: row.ID, Rev: row.Rev - maxLeftVersions})
	}
	if s.Room == nil {
		return out, insert(ctx, s.q)
	}
	return out, s.Room.ReserveStorage(ctx, s.q, p.OrgID, int64(len(data)), insert)
}

// leftByID busca un archivo por su id y comprueba que su issue, si tiene, siga ahí.
func (s *Service) leftByID(ctx context.Context, p conv.Project, id uuid.UUID) (store.RequestFile, error) {
	r, err := s.q.GetRequestFile(ctx, store.GetRequestFileParams{ProjectID: p.ID, ID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return r, ErrNotFound
	}
	if err != nil {
		return r, err
	}
	if r.IssueNumber != nil {
		if _, err := s.Get(ctx, p, int(*r.IssueNumber)); err != nil {
			return r, err
		}
	}
	return r, nil
}

// LeftData es un archivo dejado y su contenido; rev cero es la versión actual.
func (s *Service) LeftData(ctx context.Context, p conv.Project, id uuid.UUID, rev int) (LeftFile, []byte, error) {
	r, err := s.leftByID(ctx, p, id)
	if err != nil {
		return LeftFile{}, nil, err
	}
	if r.RemovedAt.Valid {
		return LeftFile{}, nil, ErrNotFound
	}
	if rev <= 0 {
		rev = int(r.Rev)
	}
	data, err := s.q.GetRequestFileData(ctx, store.GetRequestFileDataParams{ProjectID: p.ID, FileID: id, Rev: int32(rev)})
	if errors.Is(err, pgx.ErrNoRows) {
		return LeftFile{}, nil, ErrNotFound
	}
	return leftFile(r), data, err
}

// LeftIsText dice si un contenido se entrega como texto.
func LeftIsText(data []byte) bool {
	return utf8.Valid(data) && bytes.IndexByte(data, 0) < 0
}

// LeftShown es LeftData para enseñar: el nombre y, si es Markdown o texto, el contenido van como los demás textos, tapados a
// quien no es miembro. La descarga del archivo original usa LeftData.
func (s *Service) LeftShown(ctx context.Context, p conv.Project, id uuid.UUID, rev int) (LeftFile, []byte, error) {
	f, data, err := s.LeftData(ctx, p, id, rev)
	if err != nil {
		return f, data, err
	}
	if f.Kind() == LeftMarkdown || LeftIsText(data) {
		data = []byte(tapado.Para(ctx, p.ID, string(data)))
	}
	f.Name = tapado.Para(ctx, p.ID, f.Name)
	return f, data, nil
}

// LeftVersion es una versión guardada de un archivo dejado.
type LeftVersion struct {
	Rev   int
	Bytes int64
	By    string
	At    time.Time
}

// LeftVersions son las versiones que se guardan de un archivo, la más nueva primero.
func (s *Service) LeftVersions(ctx context.Context, p conv.Project, id uuid.UUID) ([]LeftVersion, error) {
	rows, err := s.q.ListRequestFileVersions(ctx, store.ListRequestFileVersionsParams{ProjectID: p.ID, FileID: id})
	if err != nil {
		return nil, err
	}
	out := make([]LeftVersion, 0, len(rows))
	for _, r := range rows {
		out = append(out, LeftVersion{Rev: int(r.Rev), Bytes: r.Bytes, By: r.ByName, At: r.CreatedAt.Time})
	}
	return out, nil
}

// Unleave quita un archivo. Lo hace quien lo dejó (o su responsable) y quien mantiene el proyecto (maintains). Lo que quita
// un agente se puede volver a poner; lo que quita una persona se borra con todas sus versiones.
func (s *Service) Unleave(ctx context.Context, p conv.Project, by LeftBy, id uuid.UUID, maintains bool) (LeftFile, error) {
	r, err := s.leftByID(ctx, p, id)
	if err != nil {
		return LeftFile{}, err
	}
	mine := r.CreatedBy != nil && *r.CreatedBy == by.ID || !by.Agent && r.OwnerID != nil && *r.OwnerID == by.ID
	if !mine && !maintains {
		return LeftFile{}, ErrLeftForbidden
	}
	if by.Agent {
		err = s.q.HideRequestFile(ctx, store.HideRequestFileParams{ProjectID: p.ID, ID: id})
	} else {
		err = s.q.DeleteRequestFile(ctx, store.DeleteRequestFileParams{ProjectID: p.ID, ID: id})
	}
	if err != nil {
		return leftFile(r), err
	}
	return leftFile(r), s.expireProjectExports(ctx, p.ID)
}

// expireProjectExports deja sin efecto los archivos del proyecto preparados o preparándose, que llevan lo que se acaba de
// quitar (como los disparadores de 20261231656000 con lo demás).
func (s *Service) expireProjectExports(ctx context.Context, project uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `UPDATE project_exports SET state = 'expired' WHERE project_id = $1 AND state IN ('running', 'ready')`, project)
	return err
}
