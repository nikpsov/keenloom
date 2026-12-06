package extension

import (
	"archive/zip"
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/url"
	"path"
	"strings"
)

//go:embed files/*
var extFiles embed.FS

// BuildZip собирает Chrome MV3 расширение на лету, жёстко привязывая его к origin роутера.
func BuildZip(rawOrigin string) ([]byte, error) {
	u, err := url.Parse(strings.TrimSpace(rawOrigin))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("некорректный origin: %q", rawOrigin)
	}
	origin := u.Scheme + "://" + u.Host
	matchPattern := origin + "/*"

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)

	entries, err := fs.ReadDir(extFiles, "files")
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		data, err := extFiles.ReadFile(path.Join("files", name))
		if err != nil {
			return nil, err
		}
		if name == "manifest.json" {
			data = []byte(strings.ReplaceAll(string(data), "__PANEL_MATCH__", matchPattern))
		}
		fw, err := zw.Create("keenloom-login/" + name)
		if err != nil {
			return nil, err
		}
		if _, err := fw.Write(data); err != nil {
			return nil, err
		}
	}

	originJSON, _ := json.Marshal(origin)
	matchJSON, _ := json.Marshal(matchPattern)
	cfgJS := fmt.Sprintf("const KEENLOOM_PANEL_ORIGIN = %s;\nconst KEENLOOM_PANEL_MATCH = %s;\n", originJSON, matchJSON)

	fw, err := zw.Create("keenloom-login/config.js")
	if err != nil {
		return nil, err
	}
	if _, err := fw.Write([]byte(cfgJS)); err != nil {
		return nil, err
	}

	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
