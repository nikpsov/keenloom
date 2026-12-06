package netctrl

import "testing"

func TestParseProcNetPorts(t *testing.T) {
	udpSample := `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode ref pointer drops
   0: 00000000:DAC2 00000000:0000 07 00000000:00000000 00:00000000 00000000     0        0 12345 2 0 0
   1: 00000000:DAC3 00000000:0000 07 00000000:00000000 00:00000000 00000000     0        0 12346 2 0 0
   2: 0100007F:1E64 00000000:0000 01 00000000:00000000 00:00000000 00000000     0        0 12347 2 0 0
`
	udpPorts := ParseProcNetPorts(udpSample, false)
	wantUDP := map[int]bool{56002: true, 56003: true, 7780: true}
	if len(udpPorts) != len(wantUDP) {
		t.Fatalf("expected %d udp ports, got %v", len(wantUDP), udpPorts)
	}
	for _, p := range udpPorts {
		if !wantUDP[p] {
			t.Fatalf("unexpected udp port %d", p)
		}
	}

	tcpSample := `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 00000000000000000000000000000000:DAC0 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000 0 0 100
   1: 0100007F:9999 0100007F:1E64 01 00000000:00000000 00:00000000 00000000 0 0 101
`
	tcpPorts := ParseProcNetPorts(tcpSample, true)
	if len(tcpPorts) != 1 || tcpPorts[0] != 56000 {
		t.Fatalf("expected only LISTEN tcp port 56000, got %v", tcpPorts)
	}
}

func TestCIDRsOverlapAndValidate(t *testing.T) {
	if !CIDRsOverlap("10.77.66.1/24", "10.77.66.0/24") {
		t.Fatal("same /24 must overlap")
	}
	if !CIDRsOverlap("10.77.66.1/24", "10.77.0.1/16") {
		t.Fatal("/24 inside /16 must overlap")
	}
	if CIDRsOverlap("10.77.66.1/24", "10.77.67.1/24") {
		t.Fatal("adjacent /24 must not overlap")
	}

	if _, err := ValidateServerSubnet("10.77.66.1/24"); err != nil {
		t.Fatalf("valid subnet rejected: %v", err)
	}
	if _, err := ValidateServerSubnet("10.77.66.0/24"); err == nil {
		t.Fatal("network address .0/24 must be rejected")
	}
	if _, err := ValidateServerSubnet("10.77.66.1/32"); err == nil {
		t.Fatal("/32 must be rejected")
	}
}

func TestIsPublicIPv4(t *testing.T) {
	cases := map[string]bool{
		"109.106.138.237": true,
		"8.8.8.8":         true,
		"192.168.1.1":     false,
		"10.77.66.1":      false,
		"100.64.12.34":    false,
		"172.16.0.1":      false,
		"127.0.0.1":       false,
		"not-an-ip":       false,
	}
	for ip, want := range cases {
		if got := IsPublicIPv4(ip); got != want {
			t.Fatalf("IsPublicIPv4(%q) = %v, want %v", ip, got, want)
		}
	}
}
