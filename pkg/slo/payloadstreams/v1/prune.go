package v1

import (
	"sort"
	"time"

	"k8s.io/apimachinery/pkg/util/sets"

	"ship-status-dash/pkg/types"
)

// OutcomePending identifies an in-flight payload.
const OutcomePending = "Pending"

// PruneIDs returns item IDs outside the configured window and display set.
// The newest Accepted row for each watched stream is also kept.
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
	keep := map[uint]bool{}
	for _, item := range recentStreamItems(sorted, recent) {
		keep[item.ID] = true
	}
	for _, item := range sorted {
		if !item.OccurredAt.Before(cutoff) {
			keep[item.ID] = true
		}
	}
	for _, item := range sorted {
		if item.Outcome == "Accepted" && !item.OccurredAt.After(now) {
			keep[item.ID] = true
			break
		}
	}
	var drop []uint
	for _, item := range items {
		if !keep[item.ID] {
			drop = append(drop, item.ID)
		}
	}
	return drop
}

// DisplayItems returns the newest pending row followed by the recent completed rows per watched stream.
func DisplayItems(settings Settings, items []types.SLOWorkspaceItem) []types.SLOWorkspaceItem {
	byStream := map[string][]types.SLOWorkspaceItem{}
	for _, item := range items {
		byStream[item.GroupKey] = append(byStream[item.GroupKey], item)
	}
	var out []types.SLOWorkspaceItem
	for _, stream := range settings.Streams {
		rows := byStream[stream.Name]
		sortNewestFirst(rows)
		out = append(out, recentStreamItems(rows, settings.RecentPayloads)...)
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

func recentStreamItems(sorted []types.SLOWorkspaceItem, recent int) []types.SLOWorkspaceItem {
	var rows []types.SLOWorkspaceItem
	for _, item := range sorted {
		if item.Outcome == OutcomePending {
			rows = append(rows, item)
			break
		}
	}
	for _, item := range sorted {
		if recent == 0 {
			break
		}
		if item.Outcome != OutcomePending {
			rows = append(rows, item)
			recent--
		}
	}
	return rows
}
