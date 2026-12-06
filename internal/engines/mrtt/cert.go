package mrtt

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/nikpsov/keenloom/internal/config"
)

// EnsureServerTLS создаёт (если отсутствуют) RSA-2048 admin.crt / admin.key и admin.token
// и возвращает TLS pin формата "sha256/<base64(sha256(DER))>".
func EnsureServerTLS(stateDir, host string) (certPath, keyPath, tokenPath, pin string, err error) {
	if err = os.MkdirAll(stateDir, 0o700); err != nil {
		return "", "", "", "", err
	}
	certPath = filepath.Join(stateDir, "admin.crt")
	keyPath = filepath.Join(stateDir, "admin.key")
	tokenPath = filepath.Join(stateDir, "admin.token")

	if _, err := os.Stat(tokenPath); errors.Is(err, os.ErrNotExist) {
		tokBuf := make([]byte, 24)
		_, _ = rand.Read(tokBuf)
		if err := config.WriteFileAtomic(tokenPath, []byte(hex.EncodeToString(tokBuf)+"\n"), 0o600); err != nil {
			return "", "", "", "", err
		}
	}

	if rawCert, err := os.ReadFile(certPath); err == nil {
		if _, kerr := os.Stat(keyPath); kerr == nil {
			block, _ := pem.Decode(rawCert)
			if block != nil {
				sum := sha256.Sum256(block.Bytes)
				return certPath, keyPath, tokenPath, "sha256/" + base64.StdEncoding.EncodeToString(sum[:]), nil
			}
		}
	}

	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return "", "", "", "", fmt.Errorf("generate rsa key: %w", err)
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "keenloom-mrtt"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(10 * 365 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	if ip := net.ParseIP(host); ip != nil {
		tmpl.IPAddresses = []net.IP{ip}
	} else if host != "" {
		tmpl.DNSNames = []string{host}
	}

	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		return "", "", "", "", fmt.Errorf("create cert: %w", err)
	}

	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(priv)})

	if err := config.WriteFileAtomic(certPath, certPEM, 0o644); err != nil {
		return "", "", "", "", err
	}
	if err := config.WriteFileAtomic(keyPath, keyPEM, 0o600); err != nil {
		return "", "", "", "", err
	}

	sum := sha256.Sum256(der)
	pin = "sha256/" + base64.StdEncoding.EncodeToString(sum[:])
	return certPath, keyPath, tokenPath, pin, nil
}
