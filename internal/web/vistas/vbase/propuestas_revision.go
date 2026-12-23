package vbase

import (
	"github.com/google/uuid"
	"jighub/internal/proposals"
	"slices"
)

// askedAndPending dice si a esa cuenta se le pidió revisar y todavía no contestó.
func (vm PropVM) AskedAndPending(id uuid.UUID) bool {
	return slices.ContainsFunc(vm.Reviewers, func(q proposals.ReviewRequest) bool { return q.UserID == id && !q.Answered })
}
