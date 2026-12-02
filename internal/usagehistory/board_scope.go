package usagehistory

import "strings"

// BoardProviderScope identifies a board-visible provider and its historical metering pool.
type BoardProviderScope struct {
	Provider string
	Protocol string
	PoolID   string
}

// BoardProviderMatchKey is the provider identity as captured in historical facts.
func BoardProviderMatchKey(provider string) string {
	return providerID(provider)
}

func boardFactsPredicate(scopes []BoardProviderScope) (string, []any) {
	clauses := make([]string, 0, len(scopes))
	var args []any
	for _, scope := range scopes {
		id := providerID(scope.Provider)
		if scope.PoolID == "" {
			clauses = append(clauses, `(facts.provider = ? AND facts.logical_provider = ? AND NOT EXISTS (
 SELECT 1 FROM history_billing b WHERE b.request_id = facts.id AND COALESCE(json_extract(b.snapshot, '$.pool_id'), '') != ''))`)
			args = append(args, id, id)
			continue
		}
		// Pooled attempts can carry the protocol name in request and token history.
		// A request with attempts in several pools cannot be wholly attributed to one.
		clauses = append(clauses, `(facts.provider IN (?, ?) AND EXISTS (
 SELECT 1 FROM history_billing b WHERE b.request_id = facts.id AND json_extract(b.snapshot, '$.pool_id') = ?
) AND NOT EXISTS (
 SELECT 1 FROM history_billing b WHERE b.request_id = facts.id AND COALESCE(json_extract(b.snapshot, '$.pool_id'), '') NOT IN ('', ?)))`)
		args = append(args, id, providerID(scope.Protocol), scope.PoolID, scope.PoolID)
	}
	return boardScopeDisjunction(clauses), args
}

func boardBillingPredicate(scopes []BoardProviderScope) (string, []any) {
	clauses := make([]string, 0, len(scopes))
	var args []any
	for _, scope := range scopes {
		if scope.PoolID != "" {
			clauses = append(clauses, "json_extract(b.snapshot, '$.pool_id') = ?")
			args = append(args, scope.PoolID)
		} else {
			clauses = append(clauses, "(b.provider = ? AND COALESCE(json_extract(b.snapshot, '$.pool_id'), '') = '')")
			args = append(args, providerID(scope.Provider))
		}
	}
	return boardScopeDisjunction(clauses), args
}

func boardScopeDisjunction(clauses []string) string {
	if len(clauses) == 0 {
		return "0"
	}
	return "(" + strings.Join(clauses, " OR ") + ")"
}
