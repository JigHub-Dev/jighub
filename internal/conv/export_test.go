package conv

import "time"

// SetFollowTimeout acorta el plazo del reparto a los seguidores y devuelve cómo dejarlo como estaba.
func SetFollowTimeout(d time.Duration) func() {
	prev := discussionFollowTimeout
	discussionFollowTimeout = d
	return func() { discussionFollowTimeout = prev }
}
