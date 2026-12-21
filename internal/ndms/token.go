package ndms

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/nikpsov/keenloom/internal/config"
)

const (
	ndmcBin          = "/bin/ndmc"
	rciTokenDesc     = "keenloom"
	rciTokenHeader   = "X-NDMA-TKN"
	tokenRegenWindow = time.Minute
)

func readRCIToken(path string) (string, error) {
	if path == "" {
		return "", nil
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(raw)), nil
}

func saveRCIToken(path, tok string) error {
	return config.WriteFileAtomic(path, []byte(tok+"\n"), 0o600)
}

func mintTokenViaNDMC(ctx context.Context) (string, error) {
	tctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	out, err := exec.CommandContext(tctx, ndmcBin, "-c", "authentication token generate "+rciTokenDesc).CombinedOutput()
	text := ansiCSIRegex.ReplaceAllString(string(out), "")
	if err != nil {
		return "", fmt.Errorf("ndmc token generate: %w", err)
	}
	for _, line := range strings.Split(text, "\n") {
		if k, v, ok := strings.Cut(line, ":"); ok && strings.EqualFold(strings.TrimSpace(k), "token") {
			if tok := strings.TrimSpace(v); tok != "" {
				return tok, nil
			}
		}
	}
	return "", errors.New("ndmc token generate: token field missing")
}

// RevokeRCIToken удаляет все токены keenloom из NDMS при удалении пакета (--cleanup).
func RevokeRCIToken(ctx context.Context, tokenFile string) error {
	if tokenFile != "" {
		_ = os.Remove(tokenFile)
	}
	tctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	out, err := exec.CommandContext(tctx, ndmcBin, "-c", "show authentication token").CombinedOutput()
	if err != nil {
		return nil
	}
	ids := parseTokenIDsByUserData(ansiCSIRegex.ReplaceAllString(string(out), ""), rciTokenDesc)
	for _, id := range ids {
		dctx, dcancel := context.WithTimeout(ctx, 3*time.Second)
		_ = exec.CommandContext(dctx, ndmcBin, "-c", "authentication token delete "+id).Run()
		dcancel()
	}
	return nil
}

func parseTokenIDsByUserData(text, wantDesc string) []string {
	var ids []string
	var curID string
	for _, line := range strings.Split(text, "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		k = strings.ToLower(strings.TrimSpace(k))
		v = strings.TrimSpace(v)
		switch k {
		case "id":
			curID = v
		case "user-data":
			if v == wantDesc && curID != "" {
				ids = append(ids, curID)
				curID = ""
			}
		}
	}
	return ids
}
