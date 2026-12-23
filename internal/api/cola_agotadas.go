package api

// Los que agotaron sus intentos, con lo que se intentó en cada uno, y devolver varios a la vez (GET …/queue/exhausted y
// POST …/queue/retry).

import (
	"net/http"
	"slices"
	"strconv"
)

type queueExhaustedJSON struct {
	queueItemJSON
	// History: los últimos intentos, del más antiguo al más nuevo; texto de quien lo tuvo, nadie lo ha revisado.
	History []queueAttemptJSON `json:"history"`
}

type queueRetryIn struct {
	Numbers []int `json:"numbers"`
}

type queueRetryFailure struct {
	Number  int    `json:"number"`
	Message string `json:"message"`
}

type queueRetryJSON struct {
	Done    []int               `json:"done"`
	Skipped []int               `json:"skipped"` // no habían agotado sus intentos
	Failed  []queueRetryFailure `json:"failed"`
}

func (a *API) queueExhausted(w http.ResponseWriter, r *http.Request, c caller) {
	_, _, cp, good := a.queueFor(w, r, c)
	if !good {
		return
	}
	ctx := r.Context()
	items, err := a.iss.Issues.Queue(ctx, cp)
	if err != nil {
		a.failQueue(w, err)
		return
	}
	out := []queueExhaustedJSON{}
	for _, i := range items {
		if i.Exhausted() {
			out = append(out, queueExhaustedJSON{queueItemJSON: queueItemView(i)})
		}
	}
	page, good := paginate(w, r, out, func(i queueExhaustedJSON) string { return strconv.Itoa(i.Number) }, seqKey)
	if !good {
		return
	}
	for k := range page.Data {
		list, err := a.iss.Issues.Attempts(ctx, cp, page.Data[k].Number)
		if err != nil {
			a.failQueue(w, err)
			return
		}
		page.Data[k].History = attemptsJSON(list)
	}
	ok(w, page)
}

func (a *API) queueRetry(w http.ResponseWriter, r *http.Request, c caller) {
	r, _, cp, good := a.queueBoss(w, r, c)
	if !good {
		return
	}
	var in queueRetryIn
	if !readJSON(w, r, &in) {
		return
	}
	res, err := a.iss.Issues.RetryExhausted(r.Context(), cp, in.Numbers, c.actor.ID)
	if err != nil {
		a.failQueue(w, err)
		return
	}
	out := queueRetryJSON{Done: append([]int{}, res.Done...), Skipped: append([]int{}, res.Skipped...), Failed: []queueRetryFailure{}}
	for n, e := range res.Failed {
		out.Failed = append(out.Failed, queueRetryFailure{Number: n, Message: e.Error()})
	}
	slices.SortFunc(out.Failed, func(x, y queueRetryFailure) int { return x.Number - y.Number })
	ok(w, out)
}
