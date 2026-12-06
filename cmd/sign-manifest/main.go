package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/nikpsov/keenloom/internal/cores"
)

func main() {
	keygen := flag.Bool("keygen", false, "сгенерировать новую пару ключей Ed25519 (base64)")
	inPath := flag.String("in", "", "путь к cores-manifest.json")
	outPath := flag.String("out", "", "путь для сохранения подписанного манифеста (по умолчанию перезаписать -in)")
	keyEnv := flag.String("key-env", "CORES_ED25519_PRIVATE_KEY", "имя переменной окружения с приватным ключом base64")
	flag.Parse()

	if *keygen {
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			fmt.Fprintf(os.Stderr, "keygen failed: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("PUBLIC_KEY_B64=%s\n", base64.StdEncoding.EncodeToString(pub))
		fmt.Printf("PRIVATE_KEY_B64=%s\n", base64.StdEncoding.EncodeToString(priv))
		return
	}

	if *inPath == "" {
		fmt.Fprintln(os.Stderr, "usage: sign-manifest -in <cores-manifest.json> [-out <path>] [-key-env ENV] | -keygen")
		os.Exit(2)
	}
	target := *outPath
	if target == "" {
		target = *inPath
	}
	privB64 := strings.TrimSpace(os.Getenv(*keyEnv))
	if privB64 == "" {
		fmt.Fprintf(os.Stderr, "environment variable %s is empty\n", *keyEnv)
		os.Exit(1)
	}
	if err := signFile(*inPath, target, privB64); err != nil {
		fmt.Fprintf(os.Stderr, "sign failed: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("Signed %s successfully\n", target)
}

func parsePrivateKey(b64 string) (ed25519.PrivateKey, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil {
		return nil, fmt.Errorf("decode base64: %w", err)
	}
	switch len(raw) {
	case ed25519.PrivateKeySize:
		return ed25519.PrivateKey(raw), nil
	case ed25519.SeedSize:
		return ed25519.NewKeyFromSeed(raw), nil
	default:
		return nil, fmt.Errorf("invalid ed25519 key size %d (want 32 seed or 64 private)", len(raw))
	}
}

func signFile(inPath, outPath, privB64 string) error {
	priv, err := parsePrivateKey(privB64)
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(inPath)
	if err != nil {
		return err
	}
	var m cores.Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return fmt.Errorf("parse manifest: %w", err)
	}
	if len(m.Engines) == 0 {
		return errors.New("manifest has no engines")
	}
	m.Signature = ""
	payload, err := json.Marshal(m)
	if err != nil {
		return err
	}
	m.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(priv, payload))

	pub := priv.Public().(ed25519.PublicKey)
	if err := cores.VerifySignature(base64.StdEncoding.EncodeToString(pub), m); err != nil {
		return fmt.Errorf("self-verify failed: %w", err)
	}
	out, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	out = append(out, '\n')
	return os.WriteFile(outPath, out, 0o644)
}
