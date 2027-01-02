package storage

// The two halves of RefreshTotals, for tests which change something between
// them.
var (
	ResolveChanges = Queries.resolveChanges
	ComputeTotal   = Queries.computeTotal
	BacklogLimit   = &backlogLimit
)
