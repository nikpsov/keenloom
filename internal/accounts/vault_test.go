package accounts

import (
	"os"
	"path/filepath"
	"testing"
)

func TestVaultEncryptDecryptAndAADProtection(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "vault.key")
	accDir := filepath.Join(dir, "accounts")

	v, err := NewVault(accDir, keyPath)
	if err != nil {
		t.Fatalf("NewVault: %v", err)
	}

	meta, err := v.Save("", "Мой VK", AccountSecret{
		Transport: "vk",
		Token:     "vk1.a.test-token",
	})
	if err != nil {
		t.Fatalf("Save VK: %v", err)
	}
	if meta.ID != "vk-1" || meta.Provider != ProviderVK {
		t.Fatalf("unexpected meta: %+v", meta)
	}

	sec, err := v.GetSecret("vk-1")
	if err != nil {
		t.Fatalf("GetSecret: %v", err)
	}
	if sec.Token != "vk1.a.test-token" || sec.DeviceID == "" {
		t.Fatalf("unexpected secret: %+v", sec)
	}

	// Проверяем AAD защиту: файл vk-1.enc нельзя расшифровать как vk-2.
	rawBlob, err := os.ReadFile(filepath.Join(accDir, "vk-1.enc"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.decrypt("vk-2", rawBlob); err == nil {
		t.Fatal("expected AAD mismatch error when decrypting under wrong ID")
	}

	// MutateSecret (ротация токена)
	if err := v.MutateSecret("vk-1", func(s *AccountSecret) { s.Token = "vk1.a.rotated" }); err != nil {
		t.Fatalf("MutateSecret: %v", err)
	}
	sec2, _ := v.GetSecret("vk-1")
	if sec2.Token != "vk1.a.rotated" {
		t.Fatalf("expected rotated token, got %q", sec2.Token)
	}

	// Перезагрузка Vault с диска
	v2, err := NewVault(accDir, keyPath)
	if err != nil {
		t.Fatalf("reload Vault: %v", err)
	}
	if len(v2.List()) != 1 {
		t.Fatalf("expected 1 account after reload, got %d", len(v2.List()))
	}
}
