package exitreg

import (
	"sort"
	"sync"
)

// ExitDescriptor — контракт активного клиентского выхода (используется UI и будущим sing-box).
type ExitDescriptor struct {
	InstanceID  string `json:"instanceId"`
	Name        string `json:"name"`
	Engine      string `json:"engine"`
	Kind        string `json:"kind"`        // "tun"
	KernelIface string `json:"kernelIface"` // "opkgtun2"
	NDMSIface   string `json:"ndmsIface"`   // "OpkgTun2"
	LocalAddr   string `json:"localAddr"`   // "10.75.0.14/32"
	MTU         int    `json:"mtu"`         // 1300
	State       string `json:"state"`       // "up" | "connecting" | "degraded" | "down"
}

type Registry struct {
	mu       sync.RWMutex
	exits    map[string]ExitDescriptor
	onChange func(ExitDescriptor, bool)
}

func NewRegistry(onChange func(ExitDescriptor, bool)) *Registry {
	return &Registry{
		exits:    make(map[string]ExitDescriptor),
		onChange: onChange,
	}
}

func (r *Registry) Upsert(desc ExitDescriptor) {
	r.mu.Lock()
	r.exits[desc.InstanceID] = desc
	cb := r.onChange
	r.mu.Unlock()
	if cb != nil {
		cb(desc, false)
	}
}

func (r *Registry) Remove(instanceID string) {
	r.mu.Lock()
	prev, existed := r.exits[instanceID]
	delete(r.exits, instanceID)
	cb := r.onChange
	r.mu.Unlock()
	if existed && cb != nil {
		cb(prev, true)
	}
}

func (r *Registry) Get(instanceID string) (ExitDescriptor, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	d, ok := r.exits[instanceID]
	return d, ok
}

func (r *Registry) List() []ExitDescriptor {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]ExitDescriptor, 0, len(r.exits))
	for _, d := range r.exits {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].InstanceID < out[j].InstanceID })
	return out
}
