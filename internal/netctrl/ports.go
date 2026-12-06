package netctrl

import (
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
)

// UsedPorts содержит набор локальных портов, занятых процессами ОС.
type UsedPorts struct {
	UDP map[int]bool
	TCP map[int]bool
}

// ParseProcNetPorts извлекает локальные порты из содержимого /proc/net/{tcp,tcp6,udp,udp6}.
// Для TCP учитываются только сокеты в состоянии LISTEN (0A), для UDP — открытые/связанные сокеты (07, 01).
func ParseProcNetPorts(data string, isTCP bool) []int {
	var out []int
	seen := make(map[int]bool)
	for i, line := range strings.Split(data, "\n") {
		if i == 0 {
			continue // заголовок таблицы
		}
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		state := strings.ToUpper(fields[3])
		if isTCP {
			if state != "0A" {
				continue
			}
		} else {
			if state != "07" && state != "01" {
				continue
			}
		}
		localAddr := fields[1]
		colon := strings.LastIndexByte(localAddr, ':')
		if colon < 0 || colon+1 >= len(localAddr) {
			continue
		}
		p, err := strconv.ParseInt(localAddr[colon+1:], 16, 32)
		if err != nil || p <= 0 || p > 65535 {
			continue
		}
		port := int(p)
		if !seen[port] {
			seen[port] = true
			out = append(out, port)
		}
	}
	return out
}

// ScanSystemPorts читает /proc/net/{udp,udp6,tcp,tcp6} и возвращает все занятые порты ОС.
// На не-Linux платформах или при недоступности /proc возвращает пустые карты без ошибки.
func ScanSystemPorts() UsedPorts {
	res := UsedPorts{
		UDP: make(map[int]bool),
		TCP: make(map[int]bool),
	}
	for _, path := range []string{"/proc/net/udp", "/proc/net/udp6"} {
		if raw, err := os.ReadFile(path); err == nil {
			for _, p := range ParseProcNetPorts(string(raw), false) {
				res.UDP[p] = true
			}
		}
	}
	for _, path := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		if raw, err := os.ReadFile(path); err == nil {
			for _, p := range ParseProcNetPorts(string(raw), true) {
				res.TCP[p] = true
			}
		}
	}
	return res
}

// CIDRsOverlap проверяет, пересекаются ли две IPv4 подсети в CIDR-нотации.
func CIDRsOverlap(a, b string) bool {
	_, netA, errA := net.ParseCIDR(strings.TrimSpace(a))
	_, netB, errB := net.ParseCIDR(strings.TrimSpace(b))
	if errA != nil || errB != nil || netA == nil || netB == nil {
		return false
	}
	return netA.Contains(netB.IP) || netB.Contains(netA.IP)
}

// ValidateServerSubnet проверяет корректность IPv4 CIDR подсети сервера (например "10.77.66.1/24").
func ValidateServerSubnet(raw string) (networkCIDR string, err error) {
	raw = strings.TrimSpace(raw)
	ip, ipNet, err := net.ParseCIDR(raw)
	if err != nil {
		return "", fmt.Errorf("некорректная подсеть %q (ожидается формат вроде 10.77.66.1/24)", raw)
	}
	v4 := ip.To4()
	if v4 == nil {
		return "", fmt.Errorf("поддерживаются только IPv4-подсети (%q)", raw)
	}
	ones, bits := ipNet.Mask.Size()
	if bits != 32 || ones < 16 || ones > 30 {
		return "", fmt.Errorf("маска подсети /%d должна быть в диапазоне /16../30", ones)
	}
	// Проверяем, что указан хостовый адрес (а не адрес сети или broadcast).
	netIP := ipNet.IP.To4()
	bcast := make(net.IP, 4)
	for i := 0; i < 4; i++ {
		bcast[i] = netIP[i] | ^ipNet.Mask[i]
	}
	if v4.Equal(netIP) || v4.Equal(bcast) {
		return "", fmt.Errorf("в подсети %q укажите IP-адрес шлюза роутера (например %d.%d.%d.1/%d)", raw, netIP[0], netIP[1], netIP[2], ones)
	}
	return ipNet.String(), nil
}

// IsPublicIPv4 возвращает true, если IP является маршрутизируемым публичным («белым») IPv4.
func IsPublicIPv4(ipStr string) bool {
	ip := net.ParseIP(strings.TrimSpace(ipStr))
	if ip == nil {
		return false
	}
	v4 := ip.To4()
	if v4 == nil {
		return false
	}
	if v4.IsLoopback() || v4.IsPrivate() || v4.IsLinkLocalUnicast() || v4.IsLinkLocalMulticast() || v4.IsMulticast() || v4.IsUnspecified() {
		return false
	}
	// RFC 6598 CGNAT: 100.64.0.0/10
	if v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127 {
		return false
	}
	// RFC 5737 / TEST-NET / Benchmark 198.18.0.0/15
	if v4[0] == 198 && (v4[1] == 18 || v4[1] == 19) {
		return false
	}
	return true
}
