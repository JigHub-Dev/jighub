package proposals

import (
	"context"
	"time"

	"jighub/internal/store"
	"jighub/internal/tope"
)

// Lo que las propuestas apartan en tope.Heavy. Es una reserva por operación y pesa todo lo que hace: dentro de otra no toma
// nada. Se pide antes de cargar; con un cerrojo tomado no se espera (tryReserve), y nunca dentro de una transacción.

// unknownInput es lo que se supone cuando el tamaño de lo que se va a traer no se sabe (está en jig o sale de un parche).
const unknownInput = 1 << 20

// weigh es armar una versión: una base fija (lecturas de jig, diffs, filas) más varias copias de lo que llega.
func weigh(input int) int64 { return 32<<20 + 10*int64(min(input, CurrentLimits().Total)) }

// viewWeight es enseñar una versión guardada: cargarla una vez con lo del tronco que se compara con ella. 56 MiB como mucho con
// los topes de fábrica;
// si no cabe en el fondo de los visitantes sin cuenta, el suyo corre cuando no hay otro de visitante.
func viewWeight(stored int64) int64 { return 8<<20 + 3*min(stored, maxStored()) }

// changeWeight es actuar sobre una versión guardada (unir, poner al día, aplicar una sugerencia, subirla a su tronco): pesa lo
// que pesa armar una versión de su tamaño, así un cambio de tres líneas no cuesta como uno de megas.
func changeWeight(stored int64) int64 { return weigh(int(min(stored, int64(CurrentLimits().Total)))) }

func inputSize(in Input) int {
	n := len(in.Patch)
	for _, f := range in.Files {
		n += len(f.Content)
	}
	if in.Patch != "" || in.Source != nil { // lo que se lee de la base no guarda proporción con lo que llega
		n = max(n, unknownSize())
	}
	return n
}

// tryReserve es reserve sin espera: para quien llega con un candado tomado (ver tope.Memory).
func tryReserve(ctx context.Context, input int) (context.Context, func(), error) {
	return tope.Heavy.TryReserve(ctx, weigh(input))
}

// reserve pide la memoria de armar una versión; dentro de otra que ya la pidió no toma nada (ver tope.Memory).
func reserve(ctx context.Context, input int) (context.Context, func(), error) {
	return tope.Heavy.Reserve(ctx, weigh(input))
}

// waitWeight es lo que sigue apartado mientras se espera a jig: loaded, los bytes de la versión en la mano, con sus copias.
func waitWeight(loaded int) int64 { return 16<<20 + 5*int64(min(loaded, CurrentLimits().Total)) }

// changesLoaded son los bytes que tienen en la mano esos cambios.
func changesLoaded(changes []Change) (n int) {
	for _, c := range changes {
		n += len(c.content) + len(c.Diff)
	}
	return n
}

// readHolding es readBase mientras se prepara un cambio con loaded bytes en la mano: si jig tarda, no retiene más (tope.Await).
func (s *Service) readHolding(ctx context.Context, loaded int, project string, tx uint64, path string) (b []byte, exec, exists bool, err error) {
	err = tope.Heavy.Await(ctx, waitWeight(loaded), func() (err error) {
		b, exec, exists, err = s.readBase(ctx, project, tx, path)
		return err
	})
	return b, exec, exists, err
}

// bodyWeight es leer el cuerpo de una petición y armar con él la versión: length es Content-Length (-1 si no se sabe) y limit
// el tope de la ruta. Nunca pasa del fondo de las peticiones de un reparto de total bytes.
func bodyWeight(length, limit, total int64) int64 {
	if length < 0 || length > limit {
		length = limit
	}
	// El suelo cubre lo que un parche pequeño hace leer de la base.
	return min(weigh(int(max(length, int64(unknownSize())))), total-total/4)
}

// ReserveBody aparta, antes de leer el cuerpo de una propuesta o de una versión, lo de leerlo y armarla.
func ReserveBody(ctx context.Context, length, limit int64) (context.Context, func(), error) {
	return tope.Heavy.Reserve(ctx, bodyWeight(length, limit, tope.Heavy.Total()))
}

// ReserveFiles aparta lo de una operación sobre n archivos del tronco (aplicar sugerencias a un cambio).
func ReserveFiles(ctx context.Context, n int) (context.Context, func(), error) {
	return reserve(ctx, max(n, 1)*unknownSize())
}

// MemoryWeights son las operaciones de propuestas con lo menos y lo más que aparta cada una, para comprobar que todas caben.
func MemoryWeights(pool, apiBody, webBody int64) []tope.Weight {
	total := pool / 3 * 4
	return []tope.Weight{
		{Name: "proponer, subir versión y parche", Min: weigh(0), Max: weigh(CurrentLimits().Total)},                    // idioma: no (nombre interno)
		{Name: "ver una propuesta", Min: viewWeight(0), Max: viewWeight(maxStored())},                                   // idioma: no (nombre interno)
		{Name: "unir, poner al día, sugerencia y tronco corto", Min: changeWeight(0), Max: changeWeight(maxStored())},   // idioma: no (nombre interno)
		{Name: "sugerencias sobre un cambio", Min: weigh(unknownInput), Max: weigh(MaxSuggestions * unknownInput)},      // idioma: no (nombre interno)
		{Name: "leer el cuerpo por la API", Min: bodyWeight(0, apiBody, total), Max: bodyWeight(-1, apiBody, total)},    // idioma: no (nombre interno)
		{Name: "leer el formulario de la web", Min: bodyWeight(0, webBody, total), Max: bodyWeight(-1, webBody, total)}, // idioma: no (nombre interno)
	}
}

// ReserveView aparta lo que cuesta cargar la versión actual de pr para enseñarla. Quien la llama la suelta cuando ya no la usa.
func (s *Service) ReserveView(ctx context.Context, pr Proposal) (context.Context, func(), error) {
	n, err := s.storedBytesOf(ctx, pr)
	if err != nil {
		return ctx, nil, err
	}
	return tope.Heavy.Reserve(ctx, viewWeight(n))
}

// ReserveChange aparta lo que cuesta actuar sobre la versión actual de pr.
func (s *Service) ReserveChange(ctx context.Context, pr Proposal) (context.Context, func(), error) {
	n, err := s.storedBytesOf(ctx, pr)
	if err != nil {
		return ctx, nil, err
	}
	return tope.Heavy.Reserve(ctx, changeWeight(n))
}

// mergeWait es lo que «Unir» aguarda su turno antes de decir que no hay sitio.
const mergeWait = 20 * time.Second

// reserveMerge es ReserveChange con más paciencia. Se llama antes de tomar los cerrojos.
func (s *Service) reserveMerge(ctx context.Context, pr Proposal) (context.Context, func(), error) {
	n, err := s.storedBytesOf(ctx, pr)
	if err != nil {
		return ctx, nil, err
	}
	return tope.Heavy.ReserveWithin(ctx, changeWeight(n), mergeWait)
}

// reserveChangeOf es ReserveChange por número, para quien todavía no leyó la propuesta.
func (s *Service) reserveChangeOf(ctx context.Context, p store.Project, number int) (context.Context, func(), error) {
	pr, err := s.Get(ctx, p, number)
	if err != nil {
		return ctx, nil, err
	}
	return s.ReserveChange(ctx, pr)
}

func (s *Service) storedBytesOf(ctx context.Context, pr Proposal) (int64, error) {
	return s.q.ProposalStoredBytes(ctx, store.ProposalStoredBytesParams{ProposalID: pr.ID, Rev: int32(pr.Rev)})
}
