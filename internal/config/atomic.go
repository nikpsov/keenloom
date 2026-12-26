package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

// ErrDirectorySync означает, что rename уже состоялся. Удалять связанные
// файлы нельзя, пока неизвестно, какая версия переживёт отключение питания.
var ErrDirectorySync = errors.New("не удалось подтвердить запись каталога")

// WriteFileAtomic атомарно записывает файл через tmp + fsync + rename в той же директории.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) (err error) {
	if meter := meterFor(path); meter != nil {
		defer func() { meter.record(len(data), err) }()
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("mkdir %s: %w", dir, err)
	}

	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return fmt.Errorf("create temp in %s: %w", dir, err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("rename %s -> %s: %w", tmpName, path, err)
	}
	cleanup = false
	// На роутере закрепляем замену записи каталога после rename.
	if runtime.GOOS == "linux" {
		parent, err := os.Open(dir)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrDirectorySync, err)
		}
		defer parent.Close()
		if err := parent.Sync(); err != nil {
			return fmt.Errorf("%w %s: %w", ErrDirectorySync, dir, err)
		}
	}
	return nil
}

// WriteFileAtomicIfChanged is for small managed files with serialized writers.
// Never follow a symlink to decide that an existing file is safe to keep.
func WriteFileAtomicIfChanged(path string, data []byte, perm os.FileMode) error {
	info, err := os.Lstat(path)
	if err == nil && info.Mode().IsRegular() && info.Size() == int64(len(data)) {
		mode := perm
		if runtime.GOOS == "windows" {
			// Windows only represents the read-only attribute.
			mode = 0666
			if perm&0200 == 0 {
				mode = 0444
			}
		}
		if info.Mode() == mode {
			if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
				if meter := meterFor(path); meter != nil {
					meter.skipped.Add(1)
				}
				return nil
			}
		}
	}
	return WriteFileAtomic(path, data, perm)
}

func WriteJSONAtomicIfChanged(path string, v any, perm os.FileMode) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return WriteFileAtomicIfChanged(path, append(raw, '\n'), perm)
}

// ReadJSONFile читает и декодирует JSON-файл в dst.
// Возвращает (false, nil), если файл отсутствует (os.ErrNotExist) или пуст.
func ReadJSONFile(path string, dst any) (bool, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	if len(raw) == 0 {
		return false, nil
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return false, err
	}
	return true, nil
}

// WriteJSONAtomic сериализует v в отформатированный JSON (с завершающим '\n') и атомарно записывает на диск.
func WriteJSONAtomic(path string, v any, perm os.FileMode) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return WriteFileAtomic(path, append(raw, '\n'), perm)
}
