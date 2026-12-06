package cores

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
)

type ArchArtifact struct {
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

type EngineManifestEntry struct {
	Version            string                  `json:"version"`
	UpstreamSHA        string                  `json:"upstreamSha"`
	MinKeenloomVersion string                  `json:"minKeenloomVersion,omitempty"`
	Notes              string                  `json:"notes,omitempty"`
	Binaries           []string                `json:"binaries"`
	Artifacts          map[string]ArchArtifact `json:"artifacts"` // key: aarch64-3.10 | mipsel-3.4 | mips-3.4
}

type Manifest struct {
	GeneratedAt string                         `json:"generatedAt"`
	Engines     map[string]EngineManifestEntry `json:"engines"`
	Signature   string                         `json:"signature,omitempty"` // base64 Ed25519 over canonical payload without signature
}

// VerifySignature проверяет Ed25519-подпись манифеста, если задан публичный ключ.
func VerifySignature(pubKeyB64 string, m Manifest) error {
	if strings.TrimSpace(pubKeyB64) == "" {
		return nil
	}
	if m.Signature == "" {
		return errors.New("манифест ядер не подписан")
	}
	pub, err := base64.StdEncoding.DecodeString(strings.TrimSpace(pubKeyB64))
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return errors.New("некорректный публичный ключ Ed25519")
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(m.Signature))
	if err != nil || len(sig) != ed25519.SignatureSize {
		return errors.New("некорректный формат подписи Ed25519")
	}
	unsigned := m
	unsigned.Signature = ""
	payload, err := json.Marshal(unsigned)
	if err != nil {
		return err
	}
	if !ed25519.Verify(ed25519.PublicKey(pub), payload, sig) {
		return errors.New("подпись Ed25519 манифеста ядер недействительна")
	}
	return nil
}

// DetectEntwareArch определяет целевую архитектуру Entware.
func DetectEntwareArch() string {
	if out, err := exec.Command("/opt/bin/opkg", "print-architecture").Output(); err == nil {
		text := string(out)
		for _, a := range []string{"aarch64-3.10", "mipsel-3.4", "mips-3.4"} {
			if strings.Contains(text, a) {
				return a
			}
		}
	}
	switch runtime.GOARCH {
	case "arm64":
		return "aarch64-3.10"
	case "mipsle":
		return "mipsel-3.4"
	case "mips":
		return "mips-3.4"
	default:
		return fmt.Sprintf("%s-%s", runtime.GOOS, runtime.GOARCH)
	}
}
