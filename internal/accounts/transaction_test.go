package accounts

import (
	"os"
	"testing"
)

func TestIndexFailurePreservesAccount(t *testing.T) {
	v, e := NewVault(t.TempDir(), t.TempDir()+"/key")
	if e != nil {
		t.Fatal(e)
	}
	a, e := v.Save("", "A", AccountSecret{Transport: "vk", Token: "old"})
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Rename(v.indexPath(), v.indexPath()+".bak"); e != nil {
		t.Fatal(e)
	}
	if e = os.Mkdir(v.indexPath(), 0700); e != nil {
		t.Fatal(e)
	}
	_, e = v.Save(a.ID, "B", AccountSecret{Transport: "vk", Token: "new"})
	sec, se := v.GetSecret(a.ID)
	if e == nil || sec.Token != "old" || se != nil {
		t.Fatal("save rollback", e, se)
	}
	e = v.Delete(a.ID)
	_, ok := v.GetMeta(a.ID)
	_, e2 := os.Stat(v.encPath(a.ID))
	if e == nil || !ok || e2 != nil {
		t.Fatal("delete rollback", e, ok, e2)
	}
}

func TestSecretSlotsSurviveReopen(t *testing.T) {
	dir, key := t.TempDir(), t.TempDir()+"/key"
	for _, value := range []string{"one", "two", "three"} {
		v, e := NewVault(dir, key)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = v.Save("vk-1", "A", AccountSecret{Transport: "vk", Token: value}); e != nil {
			t.Fatal(e)
		}
		v, e = NewVault(dir, key)
		if e != nil {
			t.Fatal(e)
		}
		sec, e := v.GetSecret("vk-1")
		if e != nil || sec.Token != value {
			t.Fatal("slot mismatch", e)
		}
	}
}
