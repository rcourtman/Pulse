package dockeragent

import (
	"slices"
	"strings"
)

// NetworkDependents indexes container: references on one runtime. Both the
// server's readiness projection and the agent's live check include stopped
// siblings, which would otherwise restart against a missing network owner.
type NetworkDependents map[string][]networkUser

type networkUser struct {
	id, name, ref string
}

func (d NetworkDependents) Add(id, name, mode string) {
	kind, ref, ok := strings.Cut(strings.TrimSpace(mode), ":")
	ref = strings.TrimPrefix(strings.TrimSpace(ref), "/")
	if !ok || !strings.EqualFold(kind, "container") || ref == "" {
		return
	}
	id = strings.ToLower(strings.TrimSpace(id))
	name = strings.TrimPrefix(strings.TrimSpace(name), "/")
	if name == "" {
		name = id[:min(len(id), 12)]
	}
	// Bucket by the shortest accepted ID prefix, then compare the entire
	// reference. A name stays case-sensitive even when it looks like an ID.
	key := networkKey(ref)
	d[key] = append(d[key], networkUser{id, name, ref})
}

func networkKey(ref string) string {
	return strings.ToLower(ref[:min(len(ref), 12)])
}

func (d NetworkDependents) For(id, name string) []string {
	if len(d) == 0 {
		return nil
	}
	id = strings.ToLower(strings.TrimSpace(id))
	name = strings.TrimPrefix(strings.TrimSpace(name), "/")
	var names []string
	for _, key := range slices.Compact([]string{networkKey(id), networkKey(name)}) {
		for _, user := range d[key] {
			if user.id == id {
				continue
			}
			ref := strings.ToLower(user.ref)
			if user.ref == name || id == ref || (len(ref) >= 12 && strings.HasPrefix(id, ref)) {
				names = append(names, user.name)
			}
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}
