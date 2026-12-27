package ndms

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
)

// NormalizeNetworkCIDR приводит произвольный IPv4 CIDR (например "192.168.9.1/24")
// к каноническому адресу сети ("192.168.9.0/24"), возвращая также IP сети и десятичную маску.
func NormalizeNetworkCIDR(raw string) (canonical, netIP, maskStr string, err error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", "", fmt.Errorf("пустой CIDR")
	}
	ip, ipNet, err := net.ParseCIDR(raw)
	if err != nil {
		return "", "", "", fmt.Errorf("некорректный CIDR %q: %w", raw, err)
	}
	v4 := ip.To4()
	if v4 == nil {
		return "", "", "", fmt.Errorf("поддерживается только IPv4 CIDR: %s", raw)
	}
	mask := net.IP(ipNet.Mask).To4()
	if mask == nil {
		return "", "", "", fmt.Errorf("некорректная маска IPv4: %s", raw)
	}
	netAddr := v4.Mask(ipNet.Mask).To4()
	ones, _ := ipNet.Mask.Size()
	return fmt.Sprintf("%s/%d", netAddr.String(), ones), netAddr.String(), mask.String(), nil
}

// CIDRsOverlap возвращает true, если две IPv4-подсети пересекаются (включая полное совпадение или вложенность).
func CIDRsOverlap(a, b string) bool {
	_, netA, errA := net.ParseCIDR(strings.TrimSpace(a))
	_, netB, errB := net.ParseCIDR(strings.TrimSpace(b))
	if errA != nil || errB != nil || netA.IP.To4() == nil || netB.IP.To4() == nil {
		return false
	}
	return netA.Contains(netB.IP) || netB.Contains(netA.IP)
}

// IsDangerousRouteCIDR отсеивает слишком широкие маршруты (например 0.0.0.0/0 или /0../7),
// которые не должны приходить от удалённых узлов Хаба.
func IsDangerousRouteCIDR(raw string) bool {
	_, ipNet, err := net.ParseCIDR(strings.TrimSpace(raw))
	if err != nil || ipNet.IP.To4() == nil {
		return true
	}
	ones, bits := ipNet.Mask.Size()
	return bits != 32 || ones < 8
}

// Для одного адреса CLI Keenetic принимает IP без маски. Одинаково для ip route и no ip route.
func routeDestination(cidr string) (string, error) {
	_, ip, mask, err := NormalizeNetworkCIDR(cidr)
	if err != nil {
		return "", err
	}
	if mask == "255.255.255.255" {
		return ip, nil
	}
	return ip + " " + mask, nil
}

func (m *OpkgTunManager) EnsureRoute(ctx context.Context, cidr, ifaceName string) error {
	ifaceName = strings.TrimSpace(ifaceName)
	if ifaceName == "" {
		return fmt.Errorf("не указан интерфейс для маршрута %s", cidr)
	}
	destination, err := routeDestination(cidr)
	if err != nil {
		return err
	}
	cmd := fmt.Sprintf("ip route %s %s auto", destination, ifaceName)
	err = m.rci.Post(ctx, map[string]any{"parse": cmd}, nil)
	m.routeErrors.record("add", ifaceName, cidr, err)
	if err != nil {
		return fmt.Errorf("add route %s via %s: %w", cidr, ifaceName, err)
	}
	return nil
}

func (m *OpkgTunManager) RemoveRoute(ctx context.Context, cidr, ifaceName string) error {
	ifaceName = strings.TrimSpace(ifaceName)
	if ifaceName == "" {
		return nil
	}
	destination, err := routeDestination(cidr)
	if err != nil {
		return err
	}
	cmd := fmt.Sprintf("no ip route %s %s", destination, ifaceName)
	err = m.rci.Post(ctx, map[string]any{"parse": cmd}, nil)
	var rci *RCIError
	if errors.As(err, &rci) {
		// Удаление отсутствующего объекта идемпотентно. Ошибка синтаксиса этого не подтверждает.
		msg := strings.ToLower(rci.Message)
		for _, s := range []string{"unable to find interface", "no such interface", "unknown interface", "no such route", "route not found"} {
			if strings.Contains(msg, s) && !strings.Contains(msg, "argument parse error") {
				err = nil
				break
			}
		}
	}
	m.routeErrors.record("delete", ifaceName, cidr, err)
	if err != nil {
		return fmt.Errorf("remove route %s via %s: %w", cidr, ifaceName, err)
	}
	return nil
}

// SyncRoutes идемпотентно синхронизирует набор статических маршрутов для указанного интерфейса NDMS:
// удаляет устаревшие маршруты из prevCIDRs и добавляет все актуальные из desiredCIDRs.
func (m *OpkgTunManager) SyncRoutes(ctx context.Context, ifaceName string, desiredCIDRs, prevCIDRs []string) error {
	_, err := m.ReconcileRoutes(ctx, ifaceName, desiredCIDRs, prevCIDRs)
	return err
}

// ReconcileRoutes возвращает подтверждённые команды, включая старые маршруты,
// которые не удалось удалить. При частичном сбое их можно убрать следующей попыткой.
func (m *OpkgTunManager) ReconcileRoutes(ctx context.Context, ifaceName string, desiredCIDRs, prevCIDRs []string) ([]string, error) {
	ifaceName = strings.TrimSpace(ifaceName)
	if ifaceName == "" {
		return prevCIDRs, errors.New("не указан интерфейс для маршрутов")
	}
	var result []string
	var failures error
	desired := make(map[string]bool, len(desiredCIDRs))
	var desiredOrdered []string
	for _, raw := range desiredCIDRs {
		canon, _, _, err := NormalizeNetworkCIDR(raw)
		if err != nil {
			// Не снимаем рабочие маршруты при некорректном новом плане.
			return prevCIDRs, err
		}
		if !desired[canon] {
			desired[canon] = true
			desiredOrdered = append(desiredOrdered, canon)
		}
	}
	previous := make(map[string]bool, len(prevCIDRs))
	for _, raw := range prevCIDRs {
		canon, _, _, err := NormalizeNetworkCIDR(raw)
		if err != nil {
			failures = errors.Join(failures, err)
			continue
		}
		if previous[canon] {
			continue
		}
		previous[canon] = true
		if !desired[canon] {
			if err := m.RemoveRoute(ctx, canon, ifaceName); err != nil {
				result = append(result, canon)
				failures = errors.Join(failures, err)
			}
		}
	}
	for _, canon := range desiredOrdered {
		if err := m.EnsureRoute(ctx, canon, ifaceName); err != nil {
			failures = errors.Join(failures, err)
			if !previous[canon] {
				continue
			}
		}
		result = append(result, canon)
	}
	return result, failures
}
