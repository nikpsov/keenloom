package backup

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ExportToWriter собирает .tar.gz архив выбранных секций и записывает его в w.
// Если sectionIDs пуст, включаются все секции, для которых есть данные на диске.
func (m *Manager) ExportToWriter(w io.Writer, sectionIDs []string, kind string, updateMeta *UpdateMeta) (Manifest, error) {
	if kind == "" {
		kind = KindManual
	}

	selectedSpecs, err := m.resolveSelectedSpecs(sectionIDs)
	if err != nil {
		return Manifest{}, err
	}

	now := m.now()
	var appMeta AppMeta
	var cores []CoreRef
	if m.env != nil {
		appMeta = m.env.AppMeta()
		cores = m.env.InstalledCores()
	}

	var manifestSections []SectionInfo
	var manifestFiles []FileEntry
	var diskFiles []diskFile
	var totalBytes int64

	for _, spec := range selectedSpecs {
		files := m.collectSectionFiles(spec)
		if len(files) == 0 {
			continue
		}
		var secSize int64
		for _, df := range files {
			sum, actualSize, herr := hashFileSHA256(df.absPath)
			if herr != nil {
				return Manifest{}, fmt.Errorf("hash %s: %w", df.relPath, herr)
			}
			totalBytes += actualSize
			if totalBytes > MaxExtractedBytes {
				return Manifest{}, fmt.Errorf("размер данных бэкапа превышает лимит %d МБ", MaxExtractedBytes>>20)
			}
			if len(manifestFiles) >= MaxFiles {
				return Manifest{}, fmt.Errorf("количество файлов бэкапа превышает лимит %d", MaxFiles)
			}
			df.size = actualSize
			secSize += actualSize
			diskFiles = append(diskFiles, df)
			manifestFiles = append(manifestFiles, FileEntry{
				Path:      df.relPath,
				SectionID: spec.ID,
				Size:      actualSize,
				Mode:      normalizeFileMode(df.mode),
				SHA256:    sum,
			})
		}
		manifestSections = append(manifestSections, SectionInfo{
			ID:          spec.ID,
			Label:       spec.Label,
			Description: spec.Description,
			Summary:     m.summarizeSection(spec.ID),
			HasSecrets:  spec.HasSecrets,
			HasData:     true,
			FileCount:   len(files),
			SizeBytes:   secSize,
			ModuleID:    spec.ModuleID,
		})
	}

	if len(manifestFiles) == 0 {
		return Manifest{}, errors.New("в выбранных секциях нет данных для резервного копирования")
	}

	manifest := Manifest{
		FormatVersion: FormatVersion,
		CreatedAt:     now,
		Kind:          kind,
		App:           appMeta,
		UpdateMeta:    updateMeta,
		Cores:         cores,
		Sections:      manifestSections,
		Files:         manifestFiles,
	}

	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return Manifest{}, fmt.Errorf("marshal manifest: %w", err)
	}
	manifestBytes = append(manifestBytes, '\n')

	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)

	if err := writeTarBytes(tw, "manifest.json", manifestBytes, 0o600, now); err != nil {
		_ = tw.Close()
		_ = gz.Close()
		return Manifest{}, err
	}

	for i, df := range diskFiles {
		if err := writeTarFile(tw, "files/"+df.relPath, df.absPath, manifestFiles[i].SHA256, df.size, normalizeFileMode(df.mode), now); err != nil {
			_ = tw.Close()
			_ = gz.Close()
			return Manifest{}, err
		}
	}

	if err := tw.Close(); err != nil {
		_ = gz.Close()
		return Manifest{}, fmt.Errorf("close tar: %w", err)
	}
	if err := gz.Close(); err != nil {
		return Manifest{}, fmt.Errorf("close gzip: %w", err)
	}

	return manifest, nil
}

func (m *Manager) resolveSelectedSpecs(sectionIDs []string) ([]sectionSpec, error) {
	if len(sectionIDs) == 0 {
		out := make([]sectionSpec, len(allSections))
		copy(out, allSections)
		return out, nil
	}
	want := make(map[string]bool, len(sectionIDs))
	for _, raw := range sectionIDs {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, ok := findSectionSpec(id); !ok {
			return nil, fmt.Errorf("неизвестная секция бэкапа: %q", id)
		}
		want[id] = true
	}
	if len(want) == 0 {
		return nil, errors.New("не выбрано ни одной секции")
	}
	var out []sectionSpec
	for _, spec := range allSections {
		if want[spec.ID] {
			out = append(out, spec)
		}
	}
	return out, nil
}

func normalizeFileMode(mode uint32) uint32 {
	perm := mode & 0o777
	if perm == 0 {
		return 0o600
	}
	return perm
}

func hashFileSHA256(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func writeTarBytes(tw *tar.Writer, name string, data []byte, mode int64, modTime time.Time) error {
	hdr := &tar.Header{
		Name:     name,
		Mode:     mode,
		Size:     int64(len(data)),
		ModTime:  modTime,
		Typeflag: tar.TypeReg,
	}
	if err := tw.WriteHeader(hdr); err != nil {
		return fmt.Errorf("tar header %s: %w", name, err)
	}
	if _, err := tw.Write(data); err != nil {
		return fmt.Errorf("tar write %s: %w", name, err)
	}
	return nil
}

func writeTarFile(tw *tar.Writer, tarName, absPath, expectedHash string, expectedSize int64, mode uint32, modTime time.Time) error {
	f, err := os.Open(absPath)
	if err != nil {
		return fmt.Errorf("open %s: %w", absPath, err)
	}
	defer f.Close()

	hdr := &tar.Header{
		Name:     tarName,
		Mode:     int64(mode),
		Size:     expectedSize,
		ModTime:  modTime,
		Typeflag: tar.TypeReg,
	}
	if err := tw.WriteHeader(hdr); err != nil {
		return fmt.Errorf("tar header %s: %w", tarName, err)
	}
	h := sha256.New()
	written, err := io.Copy(io.MultiWriter(tw, h), io.LimitReader(f, expectedSize))
	if err != nil {
		return fmt.Errorf("tar copy %s: %w", tarName, err)
	}
	if hex.EncodeToString(h.Sum(nil)) != expectedHash {
		return fmt.Errorf("Файл %s изменился во время копирования. Повторите создание копии.", tarName)
	}
	if written != expectedSize {
		return fmt.Errorf("размер файла %s изменился во время архивации (%d != %d)", tarName, written, expectedSize)
	}
	return nil
}

type verifiedTarFile struct {
	size   int64
	sha256 string
}

// inspectArchiveFile полностью проверяет .tar.gz архив (формат, Zip Slip, лимиты, SHA-256 каждого файла)
// без записи на диск и возвращает проверенный Manifest и предупреждения совместимости.
func (m *Manager) inspectArchiveFile(archivePath string) (Manifest, []string, error) {
	f, err := os.Open(archivePath)
	if err != nil {
		return Manifest{}, nil, fmt.Errorf("open archive: %w", err)
	}
	defer f.Close()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return Manifest{}, nil, fmt.Errorf("файл не является корректным архивом .tar.gz: %w", err)
	}
	defer gz.Close()

	tr := tar.NewReader(gz)

	var manifestRaw []byte
	foundFiles := make(map[string]verifiedTarFile)
	var totalBytes int64
	fileCount := 0

	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return Manifest{}, nil, fmt.Errorf("ошибка чтения tar-архива: %w", err)
		}

		if hdr.Typeflag == tar.TypeDir {
			continue
		}
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
			return Manifest{}, nil, fmt.Errorf("архив содержит недопустимый тип записи (%q: %v)", hdr.Name, hdr.Typeflag)
		}

		cleanName, err := validateTarEntryName(hdr.Name)
		if err != nil {
			return Manifest{}, nil, err
		}

		fileCount++
		if fileCount > MaxFiles+1 {
			return Manifest{}, nil, fmt.Errorf("архив содержит слишком много файлов (лимит %d)", MaxFiles)
		}
		if hdr.Size < 0 || totalBytes+hdr.Size > MaxExtractedBytes {
			return Manifest{}, nil, fmt.Errorf("распакованный размер архива превышает лимит %d МБ", MaxExtractedBytes>>20)
		}

		if cleanName == "manifest.json" {
			if len(manifestRaw) > 0 {
				return Manifest{}, nil, errors.New("дублирующийся manifest.json в архиве")
			}
			if hdr.Size > 2<<20 {
				return Manifest{}, nil, errors.New("manifest.json превышает допустимый размер")
			}
			data, rerr := io.ReadAll(io.LimitReader(tr, hdr.Size+1))
			if rerr != nil {
				return Manifest{}, nil, fmt.Errorf("чтение manifest.json: %w", rerr)
			}
			if int64(len(data)) != hdr.Size {
				return Manifest{}, nil, errors.New("размер manifest.json не совпадает с заголовком tar")
			}
			totalBytes += int64(len(data))
			manifestRaw = data
			continue
		}

		if !strings.HasPrefix(cleanName, "files/") {
			return Manifest{}, nil, fmt.Errorf("архив содержит неожиданный путь %q", cleanName)
		}
		relPath := strings.TrimPrefix(cleanName, "files/")
		if relPath == "" {
			return Manifest{}, nil, errors.New("пустой путь файла в архиве")
		}
		if _, dup := foundFiles[relPath]; dup {
			return Manifest{}, nil, fmt.Errorf("дублирующийся файл в архиве: %s", relPath)
		}

		h := sha256.New()
		n, cerr := io.Copy(h, io.LimitReader(tr, MaxExtractedBytes-totalBytes+1))
		if cerr != nil {
			return Manifest{}, nil, fmt.Errorf("чтение %s: %w", relPath, cerr)
		}
		totalBytes += n
		if totalBytes > MaxExtractedBytes {
			return Manifest{}, nil, fmt.Errorf("распакованный размер архива превышает лимит %d МБ", MaxExtractedBytes>>20)
		}
		foundFiles[relPath] = verifiedTarFile{
			size:   n,
			sha256: hex.EncodeToString(h.Sum(nil)),
		}
	}

	if len(manifestRaw) == 0 {
		return Manifest{}, nil, errors.New("в архиве отсутствует manifest.json (не бэкап keenloom)")
	}

	var manifest Manifest
	if err := json.Unmarshal(manifestRaw, &manifest); err != nil {
		return Manifest{}, nil, fmt.Errorf("повреждён manifest.json: %w", err)
	}
	if manifest.FormatVersion != FormatVersion {
		return Manifest{}, nil, fmt.Errorf("неподдерживаемая версия формата бэкапа: %d (поддерживается %d)", manifest.FormatVersion, FormatVersion)
	}
	if len(manifest.Files) == 0 || len(manifest.Sections) == 0 {
		return Manifest{}, nil, errors.New("бэкап не содержит секций или файлов")
	}

	declaredPaths := make(map[string]struct{}, len(manifest.Files))
	sectionFileCounts := make(map[string]int)

	for _, fe := range manifest.Files {
		spec, ok := findSectionSpec(fe.SectionID)
		if !ok {
			return Manifest{}, nil, fmt.Errorf("неизвестная секция %q в manifest.json", fe.SectionID)
		}
		if !fileBelongsToSection(fe.Path, spec) {
			return Manifest{}, nil, fmt.Errorf("файл %q не относится к секции %q", fe.Path, fe.SectionID)
		}
		if _, dup := declaredPaths[fe.Path]; dup {
			return Manifest{}, nil, fmt.Errorf("дублирующаяся запись %q в manifest.json", fe.Path)
		}
		declaredPaths[fe.Path] = struct{}{}

		actual, exists := foundFiles[fe.Path]
		if !exists {
			return Manifest{}, nil, fmt.Errorf("в архиве отсутствует заявленный файл %s", fe.Path)
		}
		if actual.size != fe.Size {
			return Manifest{}, nil, fmt.Errorf("несовпадение размера файла %s (%d != %d)", fe.Path, actual.size, fe.Size)
		}
		if !strings.EqualFold(actual.sha256, strings.TrimSpace(fe.SHA256)) {
			return Manifest{}, nil, fmt.Errorf("нарушена контрольная сумма SHA-256 файла %s", fe.Path)
		}
		sectionFileCounts[fe.SectionID]++
	}

	for path := range foundFiles {
		if _, ok := declaredPaths[path]; !ok {
			return Manifest{}, nil, fmt.Errorf("в архиве обнаружен незаявленный файл %s", path)
		}
	}

	// Определяем несовместимость архитектуры для бинарных секций (cores, binary).
	archMismatchReason := ""
	if m.env != nil {
		curArch := strings.TrimSpace(m.env.AppMeta().Arch)
		bakArch := strings.TrimSpace(manifest.App.Arch)
		if curArch != "" && bakArch != "" && curArch != bakArch {
			archMismatchReason = fmt.Sprintf("Создан на роутере с другим процессором (%s ≠ %s) — файлы программы не подойдут, но настройки можно восстановить", bakArch, curArch)
		}
	}

	// Оставляем в manifest.Sections только валидные известные секции, у которых реально есть файлы.
	validSections := make([]SectionInfo, 0, len(manifest.Sections))
	seenSec := make(map[string]bool)
	for _, sec := range manifest.Sections {
		spec, ok := findSectionSpec(sec.ID)
		if !ok || seenSec[sec.ID] || sectionFileCounts[sec.ID] == 0 {
			continue
		}
		seenSec[sec.ID] = true
		if sec.Label == "" {
			sec.Label = spec.Label
		}
		if sec.Description == "" {
			sec.Description = spec.Description
		}
		sec.HasSecrets = spec.HasSecrets
		sec.ArchDependent = spec.ArchDependent
		sec.HasData = true
		sec.ModuleID = spec.ModuleID
		if spec.ArchDependent && archMismatchReason != "" {
			sec.IncompatibleReason = archMismatchReason
		}
		validSections = append(validSections, sec)
	}
	if len(validSections) == 0 {
		return Manifest{}, nil, errors.New("в архиве нет доступных для восстановления секций")
	}
	manifest.Sections = validSections

	warnings := m.buildInspectWarnings(manifest)
	return manifest, warnings, nil
}

func validateTarEntryName(raw string) (string, error) {
	if raw == "" || strings.ContainsRune(raw, 0) || strings.Contains(raw, "\\") {
		return "", fmt.Errorf("некорректное имя файла в архиве: %q", raw)
	}
	if strings.HasPrefix(raw, "/") {
		return "", fmt.Errorf("абсолютный путь запрещён в архиве: %q", raw)
	}
	cleaned := filepath.ToSlash(filepath.Clean(raw))
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.Contains(cleaned, "/../") {
		return "", fmt.Errorf("небезопасный путь (Zip Slip) в архиве: %q", raw)
	}
	return cleaned, nil
}

func (m *Manager) buildInspectWarnings(manifest Manifest) []string {
	var warnings []string
	if m.env == nil {
		return warnings
	}
	cur := m.env.AppMeta()
	if cur.Arch != "" && manifest.App.Arch != "" && cur.Arch != manifest.App.Arch {
		warnings = append(warnings, fmt.Sprintf(
			"Бэкап создан на роутере с другим процессором (%s → текущий %s): настройки полностью совместимы, а ядра протоколов нужно будет установить заново под текущий роутер.",
			manifest.App.Arch, cur.Arch,
		))
	}
	if cur.RouterModel != "" && manifest.App.RouterModel != "" && cur.RouterModel != manifest.App.RouterModel {
		warnings = append(warnings, fmt.Sprintf(
			"Бэкап создан на другой модели роутера (%s → текущий %s). После восстановления проверьте настройки сети и портов.",
			manifest.App.RouterModel, cur.RouterModel,
		))
	}
	if cur.Version != "" && manifest.App.Version != "" && cur.Version != manifest.App.Version {
		warnings = append(warnings, fmt.Sprintf(
			"Версия keenloom в бэкапе (%s) отличается от установленной (%s).",
			manifest.App.Version, cur.Version,
		))
	}
	return warnings
}
