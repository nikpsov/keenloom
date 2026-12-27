package api

import (
	"context"
	"net"
	"net/http"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/nikpsov/keenloom/internal/ndms"
)

func clientConnectionLabel(name, iface string) string {
	label := ndms.Desc(ndms.DescTunClient, name)
	if iface == "" {
		return label
	}
	return label + " (" + iface + ")"
}

type updateConnectionOption struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Group     string `json:"group"`
	Available bool   `json:"available"`
}

func (h *SystemHandlers) ListUpdateConnections(w http.ResponseWriter, r *http.Request) {
	options := make([]updateConnectionOption, 0)
	if runtime.GOOS != "linux" {
		writeJSON(w, http.StatusOK, options)
		return
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "не удалось получить сетевые интерфейсы", "INTERFACES_UNAVAILABLE")
		return
	}
	up := make(map[string]bool, len(ifaces))
	for _, iface := range ifaces {
		up[iface.Name] = iface.Flags&net.FlagUp != 0
	}

	managed := make(map[string]bool)
	if h.exits != nil {
		exits := h.exits.List()
		sort.SliceStable(exits, func(i, j int) bool { return exits[i].Name < exits[j].Name })
		for _, exit := range exits {
			managed[exit.KernelIface] = true
			options = append(options, updateConnectionOption{
				Group: "Keenloom", ID: "exit:" + exit.InstanceID, Label: clientConnectionLabel(exit.Name, exit.KernelIface),
				Available: exit.State == "up" && up[exit.KernelIface],
			})
		}
	}

	var labels map[string]string
	if h.opkgTun != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		labels = h.opkgTun.UpdateConnectionLabels(ctx)
	}
	var others []updateConnectionOption
	sortUpdateInterfaces(ifaces, labels)
	for _, iface := range ifaces {
		if managed[iface.Name] || !isUpdateConnection(iface, labels[iface.Name]) {
			continue
		}
		label := iface.Name
		if name := labels[iface.Name]; name != "" && name != iface.Name {
			label = name + " (" + iface.Name + ")"
		}
		item := updateConnectionOption{ID: "iface:" + iface.Name, Label: label, Available: true, Group: "Keenloom"}
		if ndms.IsOwnedDescription(labels[iface.Name]) {
			options = append(options, item)
		} else {
			item.Group = "Другие подключения"
			others = append(others, item)
		}
	}
	for _, p := range h.proxies {
		entries, err := p.List()
		if err != nil {
			continue
		}
		for _, entry := range entries {
			options = append(options, updateConnectionOption{ID: "provider:" + p.ID() + ":" + entry.ID, Label: entry.Label, Group: p.Name(), Available: entry.Available})
		}
	}
	writeJSON(w, http.StatusOK, append(options, others...))
}

func sortUpdateInterfaces(ifaces []net.Interface, labels map[string]string) {
	sort.Slice(ifaces, func(i, j int) bool {
		a, b := ifaces[i].Name, ifaces[j].Name
		ownedA, ownedB := ndms.IsOwnedDescription(labels[a]), ndms.IsOwnedDescription(labels[b])
		if ownedA != ownedB {
			return ownedA
		}
		return a < b
	})
}

// Third-party TUN and WireGuard devices can exist outside NDMS.
func isUpdateConnection(iface net.Interface, label string) bool {
	if isAlwaysIgnoredKernelIface(iface.Name) {
		return false
	}
	if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
		return false
	}
	if label != "" {
		return true
	}
	if iface.Flags&net.FlagPointToPoint == 0 || isUnlabeledModemOrStubIface(iface.Name) {
		return false
	}
	// On real Linux interfaces (Index > 0), require an IPv4 address for unlabeled P2P devices
	// so inactive/internal kernel stubs do not leak into the dropdown.
	if iface.Index > 0 && !ifaceHasIPv4(iface) {
		return false
	}
	return true
}

func isAlwaysIgnoredKernelIface(name string) bool {
	for _, prefix := range []string{"ezcfg", "qmi_br", "sit", "ip6tnl", "gretap", "erspan", "teql", "ifb"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

func isUnlabeledModemOrStubIface(name string) bool {
	for _, prefix := range []string{"wwan", "rmnet", "cdc_", "gre"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

func ifaceHasIPv4(iface net.Interface) bool {
	addrs, err := iface.Addrs()
	if err != nil {
		return false
	}
	for _, a := range addrs {
		var ip net.IP
		switch v := a.(type) {
		case *net.IPNet:
			ip = v.IP
		case *net.IPAddr:
			ip = v.IP
		}
		if ip != nil && ip.To4() != nil && !ip.IsLoopback() {
			return true
		}
	}
	return false
}
