package routing

import (
	"encoding/json"
)

// runtimeInputs is the boundary for the engine adapter. Subscription
// URLs and unreferenced connection credentials must not reach it.
type runtimeInputs struct {
	plan        *Plan
	profiles    map[string]profile
	binaryLists map[string][]byte
}

func (p *Plan) required() (map[string]bool, map[string]bool) {
	servers, lists := map[string]bool{}, map[string]bool{}
	add := func(id string) {
		if id == "" || id == "direct" || id == "block" {
			return
		}
		if g, ok := p.groups[id]; ok {
			if g.Selected != "" {
				servers[g.Selected] = true
				return
			}
			for _, member := range g.Members {
				servers[member] = true
			}
			return
		}
		servers[id] = true
	}
	add(p.fallback.Via)
	add(p.fallback.Backup)
	for _, r := range p.rules {
		add(r.Via)
		add(r.Backup)
		for _, id := range r.Lists {
			lists[id] = true
		}
	}
	return servers, lists
}

// The encrypted catalog is a single authenticated snapshot. Decode only
// selected profiles and SRS payloads, then release the transient JSON.
func (m *Module) runtimeSnapshotLocked(saved savedDraft, plan *Plan) (*runtimeInputs, error) {
	out := &runtimeInputs{plan: plan, profiles: map[string]profile{}, binaryLists: map[string][]byte{}}
	needed, lists := plan.required()
	if len(saved.Sealed) == 0 || len(needed)+len(lists) == 0 {
		return out, nil
	}
	var raw struct {
		Profiles map[string]json.RawMessage
		Files    map[string]json.RawMessage
	}
	if err := m.unsealLocked(saved, &raw); err != nil {
		return nil, err
	}
	for id := range needed {
		if data, ok := raw.Profiles[id]; ok {
			var p profile
			if json.Unmarshal(data, &p) != nil {
				return nil, broken
			}
			out.profiles[id] = p
		}
	}
	for id := range lists {
		if data, ok := raw.Files[id]; ok {
			var f listFile
			if json.Unmarshal(data, &f) != nil {
				return nil, broken
			}
			if len(f.SRS) > 0 {
				out.binaryLists[id] = f.SRS
			}
		}
	}
	return out, nil
}
