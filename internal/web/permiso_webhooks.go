package web

import "jighub/internal/authz"

func init() { machinePermLabel[string(authz.OrgWebhooks)] = "webhooks de organización" }
