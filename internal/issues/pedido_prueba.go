package issues

// La prueba de un pedido: qué cambia para quien usa el producto, capturas antes y después, un enlace para probar y los @N que
// demuestra. La escribe el agente; jighub la guarda, la enseña y comprueba lo que puede sin modelos: que los @N sean del
// pedido, que no hayan entrado otros después, que no se hayan deshecho y que las capturas sean imágenes distintas. No abre el
// enlace. Se ancla como «lo que te dejó» (pedido_dejado.go), y las capturas son archivos de ahí.
//
// Lo ve quien puede ver el proyecto: quien llama comprueba antes que puede leerlo (y, para escribir, que puede cambiarlo).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/store"
	"jighub/internal/tapado"
)

// Topes de la prueba.
const (
	MaxProofWhat    = 4000
	MaxProofShots   = 10
	MaxProofCaption = 200
	MaxProofURL     = 2000
	maxProofRevs    = 20
)

// Estados de la prueba de un pedido.
const (
	ProofNone     = "none"     // no hay
	ProofCurrent  = "current"  // cubre lo que hay
	ProofOutdated = "outdated" // entró algo después que no cubre
	ProofReverted = "reverted" // todo lo que demuestra está deshecho
)

// ProofShotIn es un par de capturas por el nombre de archivos ya dejados en el pedido. Before vacío: es algo nuevo.
type ProofShotIn struct{ Caption, Before, After string }

// ProofIn es lo que manda quien demuestra.
type ProofIn struct {
	What    string
	TryURL  string
	Shots   []ProofShotIn
	Changes []uint64 // vacío: todos los cambios del pedido que siguen puestos
}

// ProofFile es una captura: el archivo dejado y la versión que se enseñó. Gone: se quitó.
type ProofFile struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	Rev  int       `json:"rev"`
	Gone bool      `json:"-"`
}

// ProofShot es un par antes y después. Same: son los mismos bytes.
type ProofShot struct {
	Caption string     `json:"caption"`
	Before  *ProofFile `json:"before,omitempty"`
	After   *ProofFile `json:"after,omitempty"`
	Same    bool       `json:"same,omitempty"`
}

// Proof es la prueba de un pedido y lo que jighub comprobó de ella.
type Proof struct {
	State    string
	Issue    int // el issue al que está anclada; cero si es de un @N
	Rev      int
	What     string
	TryURL   string
	Shots    []ProofShot
	Changes  []uint64
	Missing  []uint64 // cambios del pedido que siguen puestos y no cubre
	Reverted []uint64 // cubiertos y deshechos
	By       string
	Agent    bool
	At       time.Time
	// Earlier son las capturas de las pruebas que esta reemplazó: cada archivo y la última versión que enseñaron. Solo lo llena
	// Proof.
	Earlier map[uuid.UUID]int
}

func noProof() Proof {
	return Proof{State: ProofNone, Shots: []ProofShot{}, Changes: []uint64{}, Missing: []uint64{}, Reverted: []uint64{}}
}

func cleanProof(in ProofIn) (ProofIn, error) {
	in.What = strings.TrimSpace(in.What)
	switch {
	case !utf8.ValidString(in.What) || strings.ContainsRune(in.What, 0):
		return in, LeftInvalid("what: no es texto válido.")
	case in.What == "":
		return in, LeftInvalid("what: di qué cambia para quien usa el producto.")
	case utf8.RuneCountInString(in.What) > MaxProofWhat:
		return in, LeftInvalid("what: es demasiado largo (4000 como mucho).")
	case len(in.Shots) > MaxProofShots:
		return in, LeftInvalid("shots: 10 pares como mucho.")
	}
	in.TryURL = strings.TrimSpace(in.TryURL)
	if in.TryURL != "" {
		u, err := url.Parse(in.TryURL)
		if err != nil || len(in.TryURL) > MaxProofURL || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" || u.User != nil ||
			strings.ContainsFunc(in.TryURL, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
			return in, LeftInvalid("try_url: tiene que ser una dirección http o https, sin usuario ni clave.")
		}
	}
	shots := make([]ProofShotIn, len(in.Shots))
	for i, x := range in.Shots {
		x.Caption = strings.TrimSpace(x.Caption)
		switch {
		case !utf8.ValidString(x.Caption) || strings.ContainsRune(x.Caption, 0) || utf8.RuneCountInString(x.Caption) > MaxProofCaption:
			return in, LeftInvalid("shots: el pie es texto de 200 como mucho.")
		case strings.TrimSpace(x.After) == "":
			return in, LeftInvalid("shots: cada par necesita la captura de después.")
		}
		shots[i] = x
	}
	in.Shots = shots
	return in, nil
}

// proofRequest son las anclas del pedido y, de sus @N, los que están deshechos.
type proofRequest struct {
	numbers  []int32
	txs      []int64
	reverted map[uint64]bool
}

func (s *Service) proofAnchors(ctx context.Context, p conv.Project, ref LeftRef) (proofRequest, error) {
	var out proofRequest
	var err error
	if out.numbers, out.txs, err = s.leftAnchors(ctx, p, ref); err != nil {
		return out, err
	}
	out.reverted, err = s.revertedOf(ctx, p, out.txs)
	return out, err
}

func (s *Service) revertedOf(ctx context.Context, p conv.Project, txs []int64) (map[uint64]bool, error) {
	out := map[uint64]bool{}
	if len(txs) == 0 {
		return out, nil
	}
	states, err := s.revertStates(ctx, p, txs)
	if err != nil {
		return nil, err
	}
	for tx, st := range states {
		if st.by != 0 {
			out[uint64(tx)] = true
		}
	}
	return out, nil
}

func (x proofRequest) standing() []uint64 {
	out := []uint64{}
	for _, tx := range x.txs {
		if !x.reverted[uint64(tx)] {
			out = append(out, uint64(tx))
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// Prove guarda la prueba de un pedido. Cada vez es una versión nueva.
func (s *Service) Prove(ctx context.Context, p conv.Project, by LeftBy, ref LeftRef, in ProofIn) (Proof, error) {
	in, err := cleanProof(in)
	if err != nil {
		return noProof(), err
	}
	req, err := s.proofAnchors(ctx, p, ref)
	if err != nil {
		return noProof(), err
	}
	changes := []int64{}
	for _, tx := range in.Changes {
		if !slices.Contains(req.txs, int64(tx)) {
			return noProof(), LeftInvalid(fmt.Sprintf("changes: el @%d no es de este pedido.", tx))
		}
		changes = append(changes, int64(tx))
	}
	if len(in.Changes) == 0 {
		for _, tx := range req.standing() {
			changes = append(changes, int64(tx))
		}
	}
	slices.Sort(changes)
	changes = slices.Compact(changes)

	shots := []ProofShot{}
	for _, x := range in.Shots {
		shot := ProofShot{Caption: x.Caption}
		var before, after []byte
		if strings.TrimSpace(x.Before) != "" {
			if shot.Before, before, err = s.proofImage(ctx, p, req, x.Before); err != nil {
				return noProof(), err
			}
		}
		if shot.After, after, err = s.proofImage(ctx, p, req, x.After); err != nil {
			return noProof(), err
		}
		shot.Same = shot.Before != nil && bytes.Equal(before, after)
		shots = append(shots, shot)
	}
	raw, err := json.Marshal(shots)
	if err != nil {
		return noProof(), err
	}

	last, err := s.q.LastRequestProofRev(ctx, store.LastRequestProofRevParams{ProjectID: p.ID, Numbers: req.numbers, Txs: req.txs})
	if err != nil {
		return noProof(), err
	}
	rev := last + 1
	params := store.InsertRequestProofParams{ProjectID: p.ID, Rev: rev, What: in.What, TryUrl: in.TryURL, Shots: raw, Changes: changes,
		CreatedBy: &by.ID, OwnerID: &by.Owner, CreatedByName: by.Name, Agent: by.Agent}
	if ref.Issue > 0 {
		n := int32(ref.Issue)
		params.IssueNumber = &n
	} else {
		tx := int64(ref.Change)
		params.ChangeTx = &tx
	}
	row, err := s.q.InsertRequestProof(ctx, params)
	if err != nil {
		return noProof(), err
	}
	if err := s.q.TrimRequestProofs(ctx, store.TrimRequestProofsParams{ProjectID: p.ID, Numbers: req.numbers, Txs: req.txs, Keep: maxProofRevs}); err != nil {
		return noProof(), err
	}
	return s.proofOf(ctx, p, row, req)
}

// proofImage busca una captura por su nombre entre lo dejado en el pedido y comprueba que sea una imagen.
func (s *Service) proofImage(ctx context.Context, p conv.Project, req proofRequest, raw string) (*ProofFile, []byte, error) {
	name, err := cleanLeftName(raw)
	if err != nil {
		return nil, nil, err
	}
	f, err := s.q.FindRequestFile(ctx, store.FindRequestFileParams{ProjectID: p.ID, Name: name, Numbers: req.numbers, Txs: req.txs})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && f.RemovedAt.Valid {
		return nil, nil, LeftInvalid("shots: no hay en el pedido un archivo «" + name + "»: déjalo antes.")
	}
	if err != nil {
		return nil, nil, err
	}
	data, err := s.q.GetRequestFileData(ctx, store.GetRequestFileDataParams{ProjectID: p.ID, FileID: f.ID, Rev: f.Rev})
	if err != nil {
		return nil, nil, err
	}
	if LeftImageType(data) == "" {
		return nil, nil, LeftInvalid("shots: «" + name + "» no es una imagen PNG, JPEG, GIF o WebP.")
	}
	return &ProofFile{ID: f.ID, Name: f.Name, Rev: int(f.Rev)}, data, nil
}

// proofOf pasa una fila a la prueba que se enseña, con lo comprobado contra el pedido de ahora y tapada a quien toque.
func (s *Service) proofOf(ctx context.Context, p conv.Project, row store.RequestProof, req proofRequest) (Proof, error) {
	out, err := s.proofFromRow(ctx, p, row)
	if err != nil {
		return noProof(), err
	}
	for _, tx := range out.Changes {
		if req.reverted[tx] {
			out.Reverted = append(out.Reverted, tx)
		}
	}
	for _, tx := range req.standing() {
		if !slices.Contains(out.Changes, tx) {
			out.Missing = append(out.Missing, tx)
		}
	}
	out.State = proofState(out)
	return out, s.fillGone(ctx, p, []*Proof{&out})
}

func proofState(x Proof) string {
	switch {
	case len(x.Changes) > 0 && len(x.Reverted) == len(x.Changes) && len(x.Missing) == 0:
		return ProofReverted
	case len(x.Missing) > 0:
		return ProofOutdated
	}
	return ProofCurrent
}

func (s *Service) proofFromRow(ctx context.Context, p conv.Project, row store.RequestProof) (Proof, error) {
	out := noProof()
	out.State, out.Rev, out.By, out.Agent, out.At = ProofCurrent, int(row.Rev), row.CreatedByName, row.Agent, row.CreatedAt.Time
	out.What, out.TryURL = tapado.Para(ctx, p.ID, row.What), tapado.Para(ctx, p.ID, row.TryUrl)
	if row.IssueNumber != nil {
		out.Issue = int(*row.IssueNumber)
	}
	if err := json.Unmarshal(row.Shots, &out.Shots); err != nil {
		return out, err
	}
	for i := range out.Shots {
		out.Shots[i].Caption = tapado.Para(ctx, p.ID, out.Shots[i].Caption)
		for _, f := range []*ProofFile{out.Shots[i].Before, out.Shots[i].After} {
			if f != nil {
				f.Name = tapado.Para(ctx, p.ID, f.Name)
			}
		}
	}
	for _, tx := range row.Changes {
		out.Changes = append(out.Changes, uint64(tx))
	}
	return out, nil
}

// fillGone marca las capturas cuyo archivo se quitó, o cuya versión ya no se guarda.
func (s *Service) fillGone(ctx context.Context, p conv.Project, proofs []*Proof) error {
	var files []*ProofFile
	var ids []uuid.UUID
	for _, x := range proofs {
		for i := range x.Shots {
			for _, f := range []*ProofFile{x.Shots[i].Before, x.Shots[i].After} {
				if f != nil {
					files, ids = append(files, f), append(ids, f.ID)
				}
			}
		}
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := s.q.ListRequestFilesByID(ctx, store.ListRequestFilesByIDParams{ProjectID: p.ID, Ids: ids})
	if err != nil {
		return err
	}
	current := map[uuid.UUID]int{}
	for _, r := range rows {
		if !r.RemovedAt.Valid {
			current[r.ID] = int(r.Rev)
		}
	}
	for _, f := range files {
		rev, there := current[f.ID]
		f.Gone = !there || f.Rev <= rev-maxLeftVersions
	}
	return nil
}

// Proof es la prueba vigente de un pedido, con lo que enseñaron las anteriores; sin ella, State es ProofNone.
func (s *Service) Proof(ctx context.Context, p conv.Project, ref LeftRef) (Proof, error) {
	req, err := s.proofAnchors(ctx, p, ref)
	if err != nil {
		return noProof(), err
	}
	return s.proofWith(ctx, p, req)
}

// ProofOf es Proof para el pedido del issue number cuando ya se leyó (x): no vuelve a leer sus cambios ni sus reversiones.
func (s *Service) ProofOf(ctx context.Context, p conv.Project, number int, x PedidoChanges) (Proof, error) {
	req := proofRequest{reverted: map[uint64]bool{}}
	req.numbers, req.txs = issueAnchors(p, number, x)
	for _, c := range x.Changes {
		if c.Project.ID == p.ID && c.RevertedBy != 0 {
			req.reverted[c.Tx] = true
		}
	}
	return s.proofWith(ctx, p, req)
}

func (s *Service) proofWith(ctx context.Context, p conv.Project, req proofRequest) (Proof, error) {
	rows, err := s.q.ListRequestProofs(ctx, store.ListRequestProofsParams{ProjectID: p.ID, Numbers: req.numbers, Txs: req.txs})
	if err != nil || len(rows) == 0 {
		return noProof(), err
	}
	out, err := s.proofOf(ctx, p, rows[0], req)
	if err != nil {
		return noProof(), err
	}
	out.Earlier = map[uuid.UUID]int{}
	for _, row := range rows[1:] {
		var shots []ProofShot
		if err := json.Unmarshal(row.Shots, &shots); err != nil {
			return noProof(), err
		}
		for _, x := range shots {
			for _, f := range []*ProofFile{x.Before, x.After} {
				if f != nil {
					out.Earlier[f.ID] = max(out.Earlier[f.ID], f.Rev)
				}
			}
		}
	}
	return out, nil
}

// Unprove quita la prueba de un pedido. La quita quien la escribió (o su responsable) y quien mantiene el proyecto. Lo que
// quita un agente se esconde; lo que quita una persona se borra con sus versiones.
func (s *Service) Unprove(ctx context.Context, p conv.Project, by LeftBy, ref LeftRef, maintains bool) error {
	req, err := s.proofAnchors(ctx, p, ref)
	if err != nil {
		return err
	}
	row, err := s.q.LatestRequestProof(ctx, store.LatestRequestProofParams{ProjectID: p.ID, Numbers: req.numbers, Txs: req.txs})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	mine := row.CreatedBy != nil && *row.CreatedBy == by.ID || !by.Agent && row.OwnerID != nil && *row.OwnerID == by.ID
	if !mine && !maintains {
		return ErrLeftForbidden
	}
	if by.Agent {
		err = s.q.HideRequestProofs(ctx, store.HideRequestProofsParams{ProjectID: p.ID, Numbers: req.numbers, Txs: req.txs})
	} else {
		err = s.q.DeleteRequestProofs(ctx, store.DeleteRequestProofsParams{ProjectID: p.ID, Numbers: req.numbers, Txs: req.txs})
	}
	if err != nil {
		return err
	}
	return s.expireProjectExports(ctx, p.ID)
}

// ProofsOnChanges dice, de cada uno de esos @N de p, la última prueba que lo cubre; para listas y para la página de un cambio.
// Marca lo deshecho entre lo pedido; no calcula Missing: quien tiene los cambios del pedido lo compara con Changes.
func (s *Service) ProofsOnChanges(ctx context.Context, p conv.Project, txs []int64) (map[uint64]Proof, error) {
	out := map[uint64]Proof{}
	if len(txs) == 0 {
		return out, nil
	}
	rows, err := s.q.ListRequestProofsCovering(ctx, store.ListRequestProofsCoveringParams{ProjectID: p.ID, Txs: txs})
	if err != nil || len(rows) == 0 {
		return out, err
	}
	var covered []int64
	for _, r := range rows {
		covered = append(covered, r.Changes...)
	}
	reverted, err := s.revertedOf(ctx, p, covered)
	if err != nil {
		return nil, err
	}
	found := []*Proof{}
	at := map[uint64]*Proof{}
	for _, r := range rows { // la más nueva primero
		var x *Proof
		for _, tx := range r.Changes {
			if !slices.Contains(txs, tx) || at[uint64(tx)] != nil {
				continue
			}
			if x == nil {
				v, err := s.proofFromRow(ctx, p, r)
				if err != nil {
					return nil, err
				}
				for _, c := range v.Changes {
					if reverted[c] {
						v.Reverted = append(v.Reverted, c)
					}
				}
				v.State = proofState(v)
				x = &v
				found = append(found, x)
			}
			at[uint64(tx)] = x
		}
	}
	if err := s.fillGone(ctx, p, found); err != nil {
		return nil, err
	}
	for tx, x := range at {
		out[tx] = *x
	}
	return out, nil
}
