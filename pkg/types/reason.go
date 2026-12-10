package types

import (
	"sort"
	"strings"
)

// reasonResultsSeparator joins merged Results. Outage descriptions render as Markdown, so each
// part becomes its own paragraph.
const reasonResultsSeparator = "\n\n"

// MergeReasonsByIdentity combines reasons that share Type and Check, the identity the dashboard
// uses for one outage. A reason with a unique identity is returned unchanged. Merged Results are
// de-duplicated and sorted so the outage description stays stable when probes finish in a
// different order. Links are de-duplicated by URL. The first occurrence of an identity keeps its
// position. The input slice is not modified.
func MergeReasonsByIdentity(reasons []Reason) []Reason {
	if len(reasons) < 2 {
		return reasons
	}
	type key struct {
		checkType CheckType
		check     string
	}
	order := make([]key, 0, len(reasons))
	groups := make(map[key][]Reason, len(reasons))
	for _, reason := range reasons {
		k := key{checkType: reason.Type, check: reason.Check}
		if _, seen := groups[k]; !seen {
			order = append(order, k)
		}
		groups[k] = append(groups[k], reason)
	}
	if len(order) == len(reasons) {
		return reasons
	}
	merged := make([]Reason, 0, len(order))
	for _, k := range order {
		group := groups[k]
		if len(group) == 1 {
			merged = append(merged, group[0])
			continue
		}
		merged = append(merged, mergeReasonGroup(group))
	}
	return merged
}

func mergeReasonGroup(group []Reason) Reason {
	out := group[0]
	parts := map[string]struct{}{}
	links := map[string]ReportedLink{}
	for _, reason := range group {
		for _, part := range strings.Split(reason.Results, reasonResultsSeparator) {
			if part = strings.TrimSpace(part); part != "" {
				parts[part] = struct{}{}
			}
		}
		for _, link := range reason.Links {
			if _, dup := links[link.URL]; !dup {
				links[link.URL] = link
			}
		}
	}
	results := make([]string, 0, len(parts))
	for part := range parts {
		results = append(results, part)
	}
	sort.Strings(results)
	out.Results = strings.Join(results, reasonResultsSeparator)

	out.Links = nil
	if len(links) > 0 {
		urls := make([]string, 0, len(links))
		for u := range links {
			urls = append(urls, u)
		}
		sort.Strings(urls)
		out.Links = make([]ReportedLink, 0, len(urls))
		for _, u := range urls {
			out.Links = append(out.Links, links[u])
		}
	}
	return out
}
