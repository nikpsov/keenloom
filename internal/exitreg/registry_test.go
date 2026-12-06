package exitreg

import "testing"

func TestExitRegistryLifecycle(t *testing.T) {
	var events int
	reg := NewRegistry(func(_ ExitDescriptor, _ bool) { events++ })

	reg.Upsert(ExitDescriptor{InstanceID: "b", Name: "B", NDMSIface: "OpkgTun3", State: "up"})
	reg.Upsert(ExitDescriptor{InstanceID: "a", Name: "A", NDMSIface: "OpkgTun2", State: "up"})

	list := reg.List()
	if len(list) != 2 || list[0].InstanceID != "a" || list[1].InstanceID != "b" {
		t.Fatalf("expected sorted list [a,b], got %+v", list)
	}
	if d, ok := reg.Get("a"); !ok || d.NDMSIface != "OpkgTun2" {
		t.Fatalf("Get(a) failed: %+v %v", d, ok)
	}
	reg.Remove("a")
	if len(reg.List()) != 1 || events != 3 {
		t.Fatalf("expected 1 exit and 3 events, got len=%d events=%d", len(reg.List()), events)
	}
}
