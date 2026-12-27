package hub

import (
	"context"
	"fmt"
	"time"

	"github.com/nikpsov/keenloom/internal/ndms"
)

// Срезы после публикации не изменяются. Не держим блокировку при чтении Linux и RCI.
func (m *Manager) setRoutePlans(plans ...ndms.RoutePlan) {
	m.mu.Lock()
	m.routePlans = plans
	m.mu.Unlock()
}

func (m *Module) Diagnostics() []string {
	m.mu.RLock()
	mgr := m.mgr
	m.mu.RUnlock()
	if mgr == nil {
		return nil
	}
	mgr.mu.Lock()
	plans := append([]ndms.RoutePlan(nil), mgr.routePlans...)
	last := mgr.lastSpokeCheckin
	mgr.mu.Unlock()
	var lines []string
	if !last.IsZero() {
		lines = append(lines, fmt.Sprintf("last_successful_checkin=%s", last.UTC().Format(time.RFC3339)))
	}
	r := &mgr.checkinError
	r.mu.Lock()
	if r.count > 0 {
		lines = append(lines, fmt.Sprintf("checkin count=%d first=%s last=%s recovered=%t", r.count, r.first.UTC().Format(time.RFC3339), r.lastFailure.UTC().Format(time.RFC3339), r.last == ""))
	}
	r.mu.Unlock()
	if len(plans) == 0 {
		return append(lines, "routes status=no_active_plan")
	}
	if plans[0].ViaExit {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		plans[0].Interface = mgr.pctx.OpkgTun.ResolveKernelName(ctx, plans[0].Interface)
	}
	return append(lines, ndms.RouteSnapshot(plans)...)
}
