package jighub

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"path"
	"slices"
	"strings"
	"time"
)

const (
	idempotencyHeader = "Idempotency-Key"
	networkRetryWait  = time.Second // antes de la única repetición de una creación tras un corte
)

// creations son los POST que crean algo y que la API deja repetir con la misma Idempotency-Key sin duplicarlo. Van sin
// «/api/v1/»; «*» es un trozo. Una que falte aquí solo se queda sin clave: no se añade ninguna de las que no la usan.
var creations = []string{
	"collections",
	"fragments",
	"fragments/*/comments",
	"fragments/*/copy",
	"orgs",
	"orgs/*/autolinks",
	"orgs/*/boards",
	"orgs/*/boards/*/copy",
	"orgs/*/boards/*/fields",
	"orgs/*/boards/*/fields/*/iterations",
	"orgs/*/boards/*/fields/*/options",
	"orgs/*/boards/*/items",
	"orgs/*/boards/*/items/*/convert",
	"orgs/*/boards/*/my-views",
	"orgs/*/boards/*/status-updates",
	"orgs/*/boards/*/views",
	"orgs/*/freezes",
	"orgs/*/invite-links",
	"orgs/*/issue-types",
	"orgs/*/milestones",
	"orgs/*/projects",
	"orgs/*/projects/empty",
	"orgs/*/projects/from-template",
	"orgs/*/properties",
	"orgs/*/replace",
	"orgs/*/reply-templates",
	"orgs/*/teams",
	"orgs/*/webhooks",
	"projects/*/*/access-requests",
	"projects/*/*/agent-notes",
	"projects/*/*/autolinks",
	"projects/*/*/automations",
	"projects/*/*/badges/key",
	"projects/*/*/changes/*/comments",
	"projects/*/*/changes/*/review-requests",
	"projects/*/*/changes/*/reviews",
	"projects/*/*/code-watch",
	"projects/*/*/commits",
	"projects/*/*/deployments",
	"projects/*/*/discussion-categories",
	"projects/*/*/discussions",
	"projects/*/*/discussions/*/comments",
	"projects/*/*/discussions/*/convert",
	"projects/*/*/discussions/*/transfer",
	"projects/*/*/environments/*/rollback",
	"projects/*/*/errands",
	"projects/*/*/exports",
	"projects/*/*/forks",
	"projects/*/*/freezes",
	"projects/*/*/freezes/*/pass-requests",
	"projects/*/*/incidents/*/notes",
	"projects/*/*/invite-links",
	"projects/*/*/issue-exports",
	"projects/*/*/issue-filters",
	"projects/*/*/issue-source-imports",
	"projects/*/*/issues",
	"projects/*/*/issues/*/comments",
	"projects/*/*/issues/*/convert",
	"projects/*/*/issues/*/plan",
	"projects/*/*/issues/*/tasks/*/sub-issue",
	"projects/*/*/issues/*/transfer",
	"projects/*/*/issues/plan",
	"projects/*/*/labels",
	"projects/*/*/markers",
	"projects/*/*/migrations",
	"projects/*/*/milestones",
	"projects/*/*/proposals",
	"projects/*/*/proposals/*/comments",
	"projects/*/*/proposals/*/revert",
	"projects/*/*/proposals/*/split",
	"projects/*/*/proposals/*/verdicts",
	"projects/*/*/proposals/*/versions",
	"projects/*/*/questions",
	"projects/*/*/recurring-issues",
	"projects/*/*/recurring-issues/*/launch",
	"projects/*/*/releases",
	"projects/*/*/releases/*/discussion",
	"projects/*/*/reply-templates",
	"projects/*/*/security-reports",
	"projects/*/*/security-reports/*/messages",
	"projects/*/*/task-runs/*/repeat",
	"projects/*/*/tasks/*/run",
	"projects/*/*/token-usage",
	"projects/*/*/trunks",
	"projects/*/*/webhooks",
	"projects/*/*/wiki/pages",
	"projects/*/*/wiki/suggestions",
	"user/issue-views",
	"user/lists",
	"user/saved-replies",
	"user/saved-searches",
}

func isCreation(method, urlPath string) bool {
	rest, ok := strings.CutPrefix(urlPath, "/api/v1/")
	return ok && method == http.MethodPost && slices.ContainsFunc(creations, func(pattern string) bool {
		matched, _ := path.Match(pattern, rest)
		return matched
	})
}

func newIdempotencyKey() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("jighub: no se pudo crear la Idempotency-Key: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}
