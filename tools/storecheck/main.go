// storecheck validates app-builder.json, its images and the built .deb against
// the CardputerZero Store guidelines (see docs/STORE.md). Exit status is 1 if
// any rule fails or a CHANGE-ME placeholder is left.
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"flag"
	"fmt"
	"image"
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type manifest struct {
	AppName     string `json:"app_name"`
	PackageName string `json:"package_name"`
	Version     string `json:"version"`
	Store       struct {
		Summary     string         `json:"summary"`
		Icon        string         `json:"icon"`
		Screenshots []string       `json:"screenshots"`
		Categories  []string       `json:"categories"`
		Permissions map[string]any `json:"permissions"`
		Author      struct {
			DisplayName string `json:"display_name"`
		} `json:"author"`
		SourceRepo string `json:"source_repo"`
		License    string `json:"license"`
		ShareCode  string `json:"share_code"`
	} `json:"store"`
}

var (
	categories = []string{"System Tools", "Development", "Hardware & IoT", "Security", "Radio & Comms", "AI",
		"Creative & Office", "Media", "Games", "Emulators", "Education", "Lifestyle", "Other"}
	permissions = []string{"camera", "microphone", "imu", "network", "additional_hardware",
		"background_service", "external_display"}

	rePkg   = regexp.MustCompile(`^[a-z0-9][a-z0-9.+-]+$`)
	reShare = regexp.MustCompile(`^[A-Z0-9]{4}$`)
	reSPDX  = regexp.MustCompile(`^[A-Za-z0-9.+-]+$`)
	reDeb   = regexp.MustCompile(`^([a-z0-9][a-z0-9.+-]+)_([^_-]+)-([^_-]+)_arm64\.deb$`)
)

type checker struct {
	out   io.Writer
	fails int
}

// printf writes one report line. A failed write to the terminal has nowhere
// better to be reported, and the exit status still carries the result.
func (c *checker) printf(format string, a ...any) { _, _ = fmt.Fprintf(c.out, format, a...) }

func (c *checker) check(ok bool, rule, detail string) {
	if ok {
		c.printf("ok    %s\n", rule)
		return
	}
	c.fails++
	c.printf("FAIL  %s: %s\n", rule, detail)
}

func (c *checker) warn(rule, detail string) { c.printf("warn  %s: %s\n", rule, detail) }

func placeholder(s string) bool { return strings.Contains(s, "CHANGE-ME") }

func main() {
	mf := flag.String("manifest", "app-builder.json", "manifest path")
	deb := flag.String("deb", "", ".deb to check (optional)")
	flag.Parse()
	c := &checker{out: os.Stdout}
	m, err := loadManifest(*mf)
	if err != nil {
		fmt.Fprintln(os.Stderr, "storecheck:", err)
		os.Exit(1)
	}
	c.manifest(m, filepath.Dir(*mf))
	if *deb != "" {
		c.deb(m, *deb)
	}
	if c.fails > 0 {
		fmt.Printf("\n%d problem(s) to fix before submitting\n", c.fails)
		os.Exit(1)
	}
	fmt.Println("\nall checks passed")
}

func loadManifest(path string) (manifest, error) {
	var m manifest
	b, err := os.ReadFile(path)
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return m, fmt.Errorf("%s: %w", path, err)
	}
	return m, nil
}

func (c *checker) manifest(m manifest, root string) {
	s := m.Store
	c.check(strings.TrimSpace(m.AppName) != "", "app_name set", "empty")
	c.check(rePkg.MatchString(m.PackageName), "package_name is a valid Debian name", strconv.Quote(m.PackageName))
	c.check(m.Version != "", "version set", "empty")
	c.check(s.Summary != "" && !strings.Contains(s.Summary, "\n"), "summary is one line", "empty or multi-line")

	img, err := loadPNG(filepath.Join(root, s.Icon))
	if err != nil {
		c.check(false, "icon", err.Error())
	} else {
		w, h := img.Bounds().Dx(), img.Bounds().Dy()
		c.check(w == h && w >= 128 && w <= 512, "icon is square, 128-512 px", fmt.Sprintf("%dx%d", w, h))
		if roundedCorners(img) {
			c.warn("icon", "transparent corners; built-in rounded corners are not recommended")
		}
	}

	c.check(len(s.Screenshots) >= 1, "at least one screenshot", "none")
	for _, p := range s.Screenshots {
		img, err := loadPNG(filepath.Join(root, p))
		if err != nil {
			c.check(false, "screenshot", err.Error())
			continue
		}
		w, h := img.Bounds().Dx(), img.Bounds().Dy()
		c.check(w == 320 && h == 170, p+" is exactly 320x170", fmt.Sprintf("%dx%d", w, h))
	}

	c.check(len(s.Categories) >= 1 && len(s.Categories) <= 2, "1-2 categories", fmt.Sprint(len(s.Categories)))
	for _, cat := range s.Categories {
		c.check(contains(categories, cat), "category "+strconv.Quote(cat)+" is on the list", "unknown category")
	}
	for _, p := range permissions {
		_, isBool := s.Permissions[p].(bool)
		c.check(isBool, "permission "+p+" declared", "must be true or false")
	}
	for p := range s.Permissions {
		c.check(contains(permissions, p), "permission "+p+" is known", "not one of the seven")
	}

	name := s.Author.DisplayName
	c.check(name != "" && !placeholder(name), "author.display_name set", "fill this in")
	c.check(reSPDX.MatchString(s.License) && !placeholder(s.License), "license is an SPDX identifier", "fill this in, e.g. MIT")
	c.check(reShare.MatchString(s.ShareCode), "share_code is 4 characters A-Z 0-9", "fill this in; it cannot change after first publish")
	switch {
	case s.SourceRepo == "":
		c.warn("source_repo", "optional but strongly recommended")
	case placeholder(s.SourceRepo):
		c.check(false, "source_repo", "fill this in or remove it")
	}
}

func (c *checker) deb(m manifest, path string) {
	base := filepath.Base(path)
	g := reDeb.FindStringSubmatch(base)
	c.check(g != nil, "deb filename is package_version-revision_arm64.deb", base)
	ctlGz, err := debMember(path, "control.tar.gz")
	if err != nil {
		c.check(false, "deb is readable", err.Error())
		return
	}
	ctl, err := parseControl(ctlGz)
	if err != nil {
		c.check(false, "deb is readable", err.Error())
		return
	}
	c.check(ctl["Package"] == m.PackageName, "deb Package matches package_name", ctl["Package"])
	c.check(strings.HasPrefix(ctl["Version"], m.Version+"-"), "deb Version matches manifest version", ctl["Version"]+" vs "+m.Version)
	c.check(ctl["Architecture"] == "arm64", "deb Architecture is arm64", ctl["Architecture"])
	if g != nil {
		c.check(g[1] == ctl["Package"] && g[2]+"-"+g[3] == ctl["Version"], "deb filename matches its control file", base)
	}
	c.launcherEntry(path)
}

// launcherEntry checks that the package's APPLaunch entry names an icon the
// package installs. APPLaunch resolves Icon relative to /usr/share/APPLaunch/
// and shows its default logo when the file is not there.
func (c *checker) launcherEntry(path string) {
	const launch = "usr/share/APPLaunch/"
	dataGz, err := debMember(path, "data.tar.gz")
	if err != nil {
		c.check(false, "deb has data.tar.gz", err.Error())
		return
	}
	files, err := tarFiles(dataGz)
	if err != nil {
		c.check(false, "deb data is readable", err.Error())
		return
	}
	var entry string
	for name := range files {
		if strings.HasPrefix(name, launch+"applications/") && strings.HasSuffix(name, ".desktop") {
			entry = name
		}
	}
	c.check(entry != "", "deb has an APPLaunch .desktop entry", launch+"applications/*.desktop")
	if entry == "" {
		return
	}
	icon := ""
	for _, ln := range strings.Split(string(files[entry]), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(ln), "Icon="); ok {
			icon = strings.TrimSpace(v)
		}
	}
	_, found := files[launch+icon]
	c.check(icon != "" && found, "launcher Icon resolves to a file in the package", "Icon="+icon+" -> /"+launch+icon)
}

// tarFiles reads every regular file of a gzipped tar, keyed by path without "./".
func tarFiles(gz []byte) (map[string][]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(zr)
	out := map[string][]byte{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		b, err := io.ReadAll(tr)
		if err != nil {
			return nil, err
		}
		out[strings.TrimPrefix(h.Name, "./")] = b
	}
}

func contains(l []string, s string) bool {
	return slices.Contains(l, s)
}

func loadPNG(path string) (image.Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }() // read-only: a close error cannot lose data
	img, kind, err := image.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if kind != "png" {
		return nil, fmt.Errorf("%s: is %s, want PNG", path, kind)
	}
	return img, nil
}

func roundedCorners(img image.Image) bool {
	b := img.Bounds()
	for _, p := range []image.Point{{b.Min.X, b.Min.Y}, {b.Max.X - 1, b.Min.Y}, {b.Min.X, b.Max.Y - 1}, {b.Max.X - 1, b.Max.Y - 1}} {
		if _, _, _, a := img.At(p.X, p.Y).RGBA(); a != 0xFFFF {
			return true
		}
	}
	return false
}

// debMember returns one member of a .deb's ar archive, e.g. control.tar.gz or
// data.tar.gz (the gzip forms are what tools/mkdeb writes).
func debMember(path, member string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	const magic = "!<arch>\n"
	if !bytes.HasPrefix(b, []byte(magic)) {
		return nil, fmt.Errorf("%s: not a .deb", path)
	}
	for b = b[len(magic):]; len(b) >= 60; {
		name := strings.TrimRight(strings.TrimSpace(string(b[:16])), "/")
		size, err := strconv.Atoi(strings.TrimSpace(string(b[48:58])))
		if err != nil || size < 0 || 60+size > len(b) {
			return nil, fmt.Errorf("%s: corrupt archive", path)
		}
		data := b[60 : 60+size]
		if name == member {
			return data, nil
		}
		next := 60 + size + size%2
		if next > len(b) {
			break
		}
		b = b[next:]
	}
	return nil, fmt.Errorf("%s: no %s", path, member)
}

func parseControl(gz []byte) (map[string]string, error) {
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if err != nil {
			return nil, fmt.Errorf("control file not found: %w", err)
		}
		if strings.TrimPrefix(h.Name, "./") != "control" {
			continue
		}
		body, err := io.ReadAll(tr)
		if err != nil {
			return nil, err
		}
		out := map[string]string{}
		for _, ln := range strings.Split(string(body), "\n") {
			if k, v, ok := strings.Cut(ln, ":"); ok && !strings.HasPrefix(ln, " ") {
				out[k] = strings.TrimSpace(v)
			}
		}
		return out, nil
	}
}
