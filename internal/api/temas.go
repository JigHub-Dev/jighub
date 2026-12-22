package api

// Los temas que sigue la cuenta del token.

import (
	"errors"
	"net/http"

	"jighub/internal/authz"
	"jighub/internal/community"
)

type followedTopicJSON struct {
	Topic     string `json:"topic"`
	Following bool   `json:"following"`
}

func (a *API) registerTopicFollows() {
	a.handle("GET /api/v1/user/topics", a.need(a.listFollowedTopics))
	a.handle("PUT /api/v1/user/topics/{topic}", a.need(a.followTopic))
	a.handle("DELETE /api/v1/user/topics/{topic}", a.need(a.unfollowTopic))
}

func (a *API) listFollowedTopics(w http.ResponseWriter, r *http.Request, c caller) {
	com, good := a.community(w)
	if !good {
		return
	}
	u, good := a.self(w, r, c, authz.UserCommunity)
	if !good {
		return
	}
	topics, err := com.FollowedTopics(r.Context(), u.ID)
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	out := make([]followedTopicJSON, 0, len(topics))
	for _, t := range topics {
		out = append(out, followedTopicJSON{Topic: t, Following: true})
	}
	if page, good := paginate(w, r, out, func(t followedTopicJSON) string { return t.Topic }, seqKey); good {
		ok(w, page)
	}
}

func (a *API) followTopic(w http.ResponseWriter, r *http.Request, c caller) {
	a.setTopicFollow(w, r, c, true)
}

func (a *API) unfollowTopic(w http.ResponseWriter, r *http.Request, c caller) {
	a.setTopicFollow(w, r, c, false)
}

func (a *API) setTopicFollow(w http.ResponseWriter, r *http.Request, c caller, follow bool) {
	com, good := a.community(w)
	if !good {
		return
	}
	u, good := a.self(w, r, c, authz.UserCommunity)
	if !good {
		return
	}
	topic := community.CleanFilter(r.PathValue("topic"))
	if topic == "" {
		fail(w, http.StatusBadRequest, "invalid_request", "Falta el tema.")
		return
	}
	var err error
	if follow {
		err = com.FollowTopic(r.Context(), u.ID, topic)
	} else {
		err = com.UnfollowTopic(r.Context(), u.ID, topic)
	}
	switch {
	case errors.Is(err, community.ErrTooManyTopics):
		fail(w, http.StatusConflict, "conflict", err.Error())
	case err != nil:
		a.failCommunity(w, err)
	default:
		ok(w, followedTopicJSON{Topic: topic, Following: follow})
	}
}
