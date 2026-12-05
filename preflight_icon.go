package main

import (
	"bytes"
	"image"
	_ "image/jpeg"
	imgpng "image/png"
	"os"
	"path/filepath"
	"strings"
)

// appIcon is the app's own icon, found in an asset catalog, so a preflight report can show it.
type appIcon struct {
	rel   string // path from the repo root
	png   []byte // the icon as PNG
	width int
	named bool // from a set named AppIcon
}

// findIcon looks in an asset catalog for an app icon set and keeps its largest image. A set
// named AppIcon wins over other icon sets (alternate icons), and a bigger image over a smaller one.
func (s *preflightScan) findIcon(catalog string) {
	sets, _ := filepath.Glob(filepath.Join(catalog, "*.appiconset"))
	more, _ := filepath.Glob(filepath.Join(catalog, "*", "*.appiconset"))
	for _, set := range append(sets, more...) {
		named := strings.TrimSuffix(filepath.Base(set), ".appiconset") == "AppIcon"
		files, _ := os.ReadDir(set)
		for _, f := range files {
			ext := strings.ToLower(filepath.Ext(f.Name()))
			if f.IsDir() || (ext != ".png" && ext != ".jpg" && ext != ".jpeg") {
				continue
			}
			path := filepath.Join(set, f.Name())
			raw, err := os.ReadFile(path)
			if err != nil || len(raw) > 8<<20 {
				continue
			}
			cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
			if err != nil {
				continue
			}
			better := s.icon.png == nil || (named && !s.icon.named) ||
				(named == s.icon.named && cfg.Width > s.icon.width)
			if !better {
				continue
			}
			if ext != ".png" { // the reports want PNG
				img, _, err := image.Decode(bytes.NewReader(raw))
				if err != nil {
					continue
				}
				var buf bytes.Buffer
				if imgpng.Encode(&buf, img) != nil {
					continue
				}
				raw = buf.Bytes()
			}
			s.icon = appIcon{rel: s.rel(path), png: raw, width: cfg.Width, named: named}
		}
	}
}

// appName is the name the App Store shows: the primary listing's name.txt, else the
// Info.plist display name or bundle name.
func (s *preflightScan) appName(cfg *Config) string {
	if cfg != nil {
		for _, loc := range []string{"en-US", "en-GB", "en-AU", "en-CA"} {
			if name, ok := readText(filepath.Join(cfg.MetadataPath(), loc, "name.txt")); ok && name != "" {
				return name
			}
		}
	}
	for _, key := range []string{"CFBundleDisplayName", "CFBundleName"} {
		if v := s.infoKeys[key]; v != "" && !strings.Contains(v, "$(") {
			return v
		}
	}
	return ""
}
