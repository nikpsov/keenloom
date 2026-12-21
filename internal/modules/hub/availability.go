package hub

import "time"

const (
	slotSeconds  = 300
	slotsPerHour = 12
	slotCount    = 24 * slotsPerHour
)

type sample struct {
	observed, up, outages uint16
}

// Only touched under rtMu. Fill gaps lazily, even when the panel was closed.
// An empty deadline means observation is suspended until the next check-in.
type availability struct {
	origin           time.Time
	slots            [slotCount]sample
	cursor, deadline int64
}

type hourView struct {
	Observed int `json:"observed"`
	Up       int `json:"up"`
	Outages  int `json:"outages"`
}

type availabilityView struct {
	End   int64        `json:"end"`
	Start int64        `json:"start"`
	Hours [24]hourView `json:"hours"`
}

// Use elapsed time for accounting: an NTP correction after boot is not an outage.
// Only the time labels in the detailed response use the current wall clock.
func (a *availability) timestamp(at time.Time) int64 {
	if a.origin.IsZero() {
		a.origin = at
	}
	return max(a.cursor, a.origin.Unix()+int64(at.Sub(a.origin)/time.Second))
}

func (a *availability) advance(now int64) {
	if a.cursor == 0 || now < a.cursor {
		*a = availability{cursor: now, origin: a.origin}
		return
	}
	first := (now/slotSeconds - slotCount + 1) * slotSeconds
	if a.cursor < first {
		clear(a.slots[:])
		a.cursor = first
	}
	for a.cursor < now {
		index := a.cursor / slotSeconds
		end := min(now, (index+1)*slotSeconds)
		s := &a.slots[index%slotCount]
		if a.deadline != 0 {
			s.observed += uint16(end - a.cursor)
			s.up += uint16(max(0, min(end, a.deadline)-a.cursor))
			if a.cursor <= a.deadline && a.deadline < end {
				s.outages++
			}
		}
		a.cursor = end
		if end%slotSeconds == 0 {
			a.slots[(index+1)%slotCount] = sample{}
		}
	}
}

func (a *availability) snapshot(now int64, view *availabilityView) string {
	a.advance(now)
	start := now/slotSeconds - slotCount + 1
	if view != nil {
		view.Start = start * slotSeconds
		view.End = now
	}
	var strip [24]byte
	for i := range strip {
		var h hourView
		for j := 0; j < slotsPerHour; j++ {
			s := a.slots[((start+int64(i*slotsPerHour+j))%slotCount+slotCount)%slotCount]
			h.Observed += int(s.observed)
			h.Up += int(s.up)
			h.Outages += int(s.outages)
		}
		if view != nil {
			view.Hours[i] = h
		}
		switch {
		case h.Observed == 0:
			strip[i] = '?'
		case h.Up == 0:
			strip[i] = '-'
		case h.Up < h.Observed:
			strip[i] = '~'
		default:
			strip[i] = '+'
		}
	}
	return string(strip[:])
}

func (m *Manager) nodeAvailability(id string, view *availabilityView) string {
	m.rtMu.Lock()
	defer m.rtMu.Unlock()
	a := m.nodeRT[id].history
	if a == nil {
		return ""
	}
	at := time.Now()
	now := a.timestamp(at)
	strip := a.snapshot(now, view)
	if view != nil {
		view.Start += at.Unix() - now
		view.End = at.Unix()
	}
	return strip
}
