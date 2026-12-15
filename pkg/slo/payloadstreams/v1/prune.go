package v1

import (
	"sort"
	"time"

	"k8s.io/apimachinery/pkg/util/sets"

	"ship-status-dash/pkg/types"
)

// PruneIDs returns item IDs outside the configured window and display set.
// The newest Accepted row and every row awaiting analysis for each watched
// stream are also kept (rows awaiting analysis are always in the display set).
// Rows for streams no longer in the watched list follow the global window only.
func PruneIDs(now time.Time, settings Settings, items []types.SLOWorkspaceItem) []uint {
	settings.resolveStreamDefaults()
	defaultWindow := settings.WindowDuration()
	watched := sets.New[string]()
	for _, stream := range settings.Streams {
		watched.Insert(stream.Name)
	}
	defaultCutoff := now.Add(-defaultWindow)
	byStream := map[string][]types.SLOWorkspaceItem{}
	var other []types.SLOWorkspaceItem
	for _, item := range items {
		if watched.Has(item.GroupKey) {
			byStream[item.GroupKey] = append(byStream[item.GroupKey], item)
			continue
		}
		other = append(other, item)
	}

	var drop []uint
	for _, stream := range settings.Streams {
		streamWindow, _ := time.ParseDuration(stream.Window)
		cutoff := now.Add(-streamWindow)
		drop = append(drop, pruneStream(now, cutoff, settings.RecentPayloads, byStream[stream.Name])...)
	}
	for _, item := range other {
		if item.OccurredAt.Before(defaultCutoff) {
			drop = append(drop, item.ID)
		}
	}
	return drop
}

func pruneStream(now, cutoff time.Time, recent int, items []types.SLOWorkspaceItem) []uint {
	if len(items) == 0 {
		return nil
	}
	sorted := append([]types.SLOWorkspaceItem(nil), items...)
	sortNewestFirst(sorted)
	keep := sets.New[uint]()
	for _, item := range displayRows(sorted, recent) {
		keep.Insert(item.ID)
	}
	for _, item := range sorted {
		if !item.OccurredAt.Before(cutoff) {
			keep.Insert(item.ID)
		}
	}
	for _, item := range sorted {
		if item.Outcome == OutcomeAccepted && !item.OccurredAt.After(now) {
			keep.Insert(item.ID)
			break
		}
	}
	var drop []uint
	for _, item := range items {
		if !keep.Has(item.ID) {
			drop = append(drop, item.ID)
		}
	}
	return drop
}

// DisplayItems returns the recent completed rows and rows awaiting analysis per
// watched stream, preceded by a newer in-flight pending row if present.
func DisplayItems(settings Settings, items []types.SLOWorkspaceItem) []types.SLOWorkspaceItem {
	byStream := map[string][]types.SLOWorkspaceItem{}
	for _, item := range items {
		byStream[item.GroupKey] = append(byStream[item.GroupKey], item)
	}
	var out []types.SLOWorkspaceItem
	for _, stream := range settings.Streams {
		rows := byStream[stream.Name]
		sortNewestFirst(rows)
		out = append(out, displayRows(rows, settings.RecentPayloads)...)
	}
	if out == nil {
		out = []types.SLOWorkspaceItem{}
	}
	return out
}

func sortNewestFirst(rows []types.SLOWorkspaceItem) {
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].OccurredAt.Equal(rows[j].OccurredAt) {
			return rows[i].ID > rows[j].ID
		}
		return rows[i].OccurredAt.After(rows[j].OccurredAt)
	})
}

// displayRows returns, newest first, the newest in-flight Pending row (only
// when it is strictly newer than every row with a controller verdict), then
// every row awaiting analysis merged with the newest recent completed rows.
// Rows awaiting analysis already have a verdict, so they never compete for the
// in-flight slot, never use a completed slot, and are never hidden by recency.
func displayRows(sorted []types.SLOWorkspaceItem, recent int) []types.SLOWorkspaceItem {
	var inFlight, newestVerdict *types.SLOWorkspaceItem
	var verdicts []types.SLOWorkspaceItem
	completed := 0
	for i := range sorted {
		item := &sorted[i]
		switch {
		case AwaitingAnalysis(*item):
			verdicts = append(verdicts, *item)
		case item.Outcome == OutcomePending:
			if inFlight == nil {
				inFlight = item
			}
			continue
		case completed < recent:
			verdicts = append(verdicts, *item)
			completed++
		}
		if newestVerdict == nil {
			newestVerdict = item
		}
	}
	var rows []types.SLOWorkspaceItem
	if inFlight != nil && (newestVerdict == nil || inFlight.OccurredAt.After(newestVerdict.OccurredAt)) {
		rows = append(rows, *inFlight)
	}
	return append(rows, verdicts...)
}
