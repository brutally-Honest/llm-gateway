package ui

import (
	"context"

	"github.com/brutally-honest/llm-gateway/internal/store"
)

// ReadDeps is the Deps a read-only command builds to call what the API routes call (spec 070,
// "Commands"): the same reader, client rules and settings, with empty caches and no sensor,
// stream or cleanup. Each new read is one exported method on Deps that takes a context and a
// query and returns the documented shape; its route and its command both call that method.
func ReadDeps(ctx context.Context, r *store.Reader, vs ViewSettings) Deps {
	return Deps{Ctx: ctx, Reader: r, Rules: vs.Rules, AttributionSkew: vs.Skew, Secrets: vs.Secrets,
		Accounts: vs.Accounts, OrgLabel: vs.OrgLabel}.withCaches()
}
