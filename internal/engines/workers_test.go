package engines

import "testing"

func TestDefaultWorkersByArch(t *testing.T) {
	cases := []struct {
		arch string
		want int
	}{
		{"mips", 9},
		{"mipsle", 9},
		{"mips-3.4", 9},
		{"mipsel-3.4", 9},
		{"mips64", 9},
		{"arm64", 27},
		{"aarch64", 27},
		{"aarch64-3.10", 27},
		{"amd64", 27},
	}
	for _, tc := range cases {
		if got := DefaultWorkers(tc.arch); got != tc.want {
			t.Errorf("DefaultWorkers(%q) = %d, want %d", tc.arch, got, tc.want)
		}
	}
}

func TestNormalizeWorkers(t *testing.T) {
	if got := NormalizeWorkers(0, "mipsel-3.4"); got != 9 {
		t.Fatalf("0 on mipsel -> %d, want 9", got)
	}
	if got := NormalizeWorkers(0, "aarch64-3.10"); got != 27 {
		t.Fatalf("0 on aarch64 -> %d, want 27", got)
	}
	if got := NormalizeWorkers(5, "arm64"); got != 9 {
		t.Fatalf("5 -> %d, want 9", got)
	}
	if got := NormalizeWorkers(20, "arm64"); got != 18 {
		t.Fatalf("20 -> %d, want 18 (floor to multiple of 9)", got)
	}
	if got := NormalizeWorkers(27, "arm64"); got != 27 {
		t.Fatalf("27 -> %d, want 27", got)
	}
	if got := NormalizeWorkers(200, "arm64"); got != MaxWorkers {
		t.Fatalf("200 -> %d, want %d", got, MaxWorkers)
	}
}
