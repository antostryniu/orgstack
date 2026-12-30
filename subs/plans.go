// Package subs implements org-level subscriptions.
//
// Plan limits live in code: editing the catalog and redeploying changes every
// org on that plan. There is no tiers table. The subscriptions table only
// records which plan each org holds. Limits are always read live from the
// catalog, never stored on the subscription row.
//
// The catalog is application configuration installed once at boot
// (subs.Configure, called by orgstack.Register). There are no plan globals:
// two apps never share a catalog in one process, and the app's Plans map is
// the single source of truth.
package subs

import "fmt"

// QuotaMembers is the quota key for org seats (members plus pending invites).
// Every plan should define it. A missing key blocks access.
const QuotaMembers = "members"

// Unlimited is a quota value that never blocks.
const Unlimited = -1

// Plan is a purchasable tier.
//
// In Quotas, zero blocks access and a missing key also blocks. Use
// Unlimited for uncapped quotas. In Features, a missing key denies access.
type Plan struct {
	Slug string
	Name string
	// Quotas holds numeric limits by quota key.
	Quotas map[string]int
	// Features holds boolean gates by feature key.
	Features map[string]bool
}

// QuotaLimit returns the numeric limit for key. A missing key returns 0
// and blocks.
func (p Plan) QuotaLimit(key string) int {
	return p.Quotas[key]
}

// Has reports whether the plan enables feature. A missing feature
// returns false.
func (p Plan) Has(feature string) bool {
	return p.Features[feature]
}

// AllowsUsage reports whether used fits within the quota for key.
// Unlimited quotas always fit.
func (p Plan) AllowsUsage(key string, used int) bool {
	return !AtLimit(p.QuotaLimit(key), used)
}

// Catalog is the subscription catalog: plans by lowercase slug plus the
// slug granted to every new org. It replaces a package-global Plans map
// so the catalog is explicit configuration.
type Catalog struct {
	Plans       map[string]Plan
	DefaultPlan string
}

// Validate rejects a catalog that could never grant a plan.
func (c Catalog) Validate() error {
	if len(c.Plans) == 0 {
		return fmt.Errorf("subs: katalog nie zawiera żadnych pakietów")
	}
	if _, ok := c.Plans[c.DefaultPlan]; !ok {
		return fmt.Errorf("subs: domyślny pakiet %q nie znajduje się w katalogu", c.DefaultPlan)
	}
	return nil
}

// PlanBySlug returns the plan for slug and whether the slug is known.
func (c Catalog) PlanBySlug(slug string) (Plan, bool) {
	plan, ok := c.Plans[slug]
	return plan, ok
}

// PlanSlugs returns every plan slug in no particular order, for CLI
// validation and UI dropdowns.
func (c Catalog) PlanSlugs() []string {
	out := make([]string, 0, len(c.Plans))
	for slug := range c.Plans {
		out = append(out, slug)
	}
	return out
}

var configured Catalog

// Configure installs the application catalog. Called once at boot by
// orgstack.Register (via orgs.Configure).
func Configure(cat Catalog) {
	configured = cat
}
