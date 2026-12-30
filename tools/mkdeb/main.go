// mkdeb builds the droid-beacon .deb using only the Go standard library, so
// the build machine needs neither dpkg nor fakeroot. It writes the standard
// ar archive: debian-binary, control.tar.gz, data.tar.gz.
//
// The launcher entry and control file live here; the systemd units and maintainer
// scripts are in packaging/.
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	_ "embed"
	"flag"
	"fmt"
	"os"
	"path"
	"strings"
	"time"

	"droidbeacon/packaging"
)

// defaultIcon is the launcher icon (100x100). The 256 and 80 px versions and the
// script that drew them are in assets/icon/.
//
//go:embed icon.png
var defaultIcon []byte

const (
	pkgName    = "droid-beacon"
	appName    = "Droid Beacon"
	binPath    = "usr/bin/" + pkgName
	helperPath = "usr/lib/" + pkgName + "/" + pkgName + "-helper"
	unitDir    = "usr/lib/systemd/system/"
	docDir     = "usr/share/doc/" + pkgName + "/"
	launchDir  = "usr/share/APPLaunch/"
	desktopDir = launchDir + "applications/"
	iconDir    = launchDir + "share/images/"
)

func main() {
	bin := flag.String("bin", pkgName, "path to the arm64 binary")
	helper := flag.String("helper", pkgName+"-helper", "path to the arm64 helper binary")
	license := flag.String("license", "LICENSE", "license file, installed as the copyright file")
	version := flag.String("version", "", "package version")
	out := flag.String("out", "", "output .deb path")
	execArgs := flag.String("exec-args", "", "extra arguments for the Exec= line, e.g. \"-rotate 90\"")
	icon := flag.String("icon", "", "icon PNG (default: the embedded launcher icon)")
	arch := flag.String("arch", "arm64", "Debian architecture")
	maint := flag.String("maintainer", "droid-beacon <noreply@localhost>", "maintainer field")
	flag.Parse()
	if *version == "" || *out == "" {
		fmt.Fprintln(os.Stderr, "mkdeb: -version and -out are required")
		os.Exit(2)
	}
	if err := build(*bin, *helper, *license, *version, *out, *execArgs, *icon, *arch, *maint); err != nil {
		fmt.Fprintln(os.Stderr, "mkdeb:", err)
		os.Exit(1)
	}
	fmt.Println("wrote", *out)
}

func build(binFile, helperFile, licenseFile, version, out, execArgs, iconFile, arch, maint string) error {
	binData, err := os.ReadFile(binFile)
	if err != nil {
		return err
	}
	helperData, err := os.ReadFile(helperFile)
	if err != nil {
		return err
	}
	licenseData, err := os.ReadFile(licenseFile)
	if err != nil {
		return err
	}
	var iconData []byte
	if iconFile != "" {
		if iconData, err = os.ReadFile(iconFile); err != nil {
			return err
		}
	} else {
		iconData = defaultIcon
	}

	exec := "/usr/bin/" + pkgName
	if execArgs != "" {
		exec += " " + execArgs
	}
	// APPLaunch resolves Icon relative to /usr/share/APPLaunch/; a bare name
	// is not found and the launcher shows its default logo instead.
	icon := strings.TrimPrefix(iconDir, launchDir) + pkgName + ".png"
	desktop := fmt.Sprintf("[Desktop Entry]\nType=Application\nName=%s\nComment=Broadcast location beacons to your droid\nExec=%s\nIcon=%s\nTerminal=false\n", appName, exec, icon)

	type file struct {
		name string
		mode int64
		data []byte
	}
	files := []file{
		{binPath, 0o755, binData},
		{desktopDir + pkgName + ".desktop", 0o644, []byte(desktop)},
		{iconDir + pkgName + ".png", 0o644, iconData},
		{helperPath, 0o755, helperData},
		{docDir + "copyright", 0o644, licenseData},
	}
	for _, unit := range []string{pkgName + "-helper.socket", pkgName + "-helper.service"} {
		b, err := packaging.Files.ReadFile(unit)
		if err != nil {
			return err
		}
		files = append(files, file{unitDir + unit, 0o644, b})
	}

	size := 0
	for _, f := range files {
		size += len(f.data)
	}
	control := fmt.Sprintf(`Package: %s
Version: %s
Architecture: %s
Maintainer: %s
Installed-Size: %d
Section: APPLaunch
Priority: optional
Description: Galaxy's Edge BLE beacon broadcaster and scanner
 Broadcasts Star Wars: Galaxy's Edge location beacons and scans for new
 ones. Runs from the Cardputer Zero launcher, on stock firmware and Gh0st OS.
`, pkgName, version, arch, maint, (size+1023)/1024)

	// data.tar.gz
	var data bytes.Buffer
	{
		gz, _ := gzip.NewWriterLevel(&data, gzip.BestCompression) // only fails for an invalid level
		tw := tar.NewWriter(gz)
		mt := time.Unix(0, 0)
		seen := map[string]bool{}
		addDirs := func(p string) error {
			parts := strings.Split(path.Dir(p), "/")
			for i := range parts {
				d := "./" + strings.Join(parts[:i+1], "/") + "/"
				if seen[d] {
					continue
				}
				seen[d] = true
				if err := tw.WriteHeader(&tar.Header{Name: d, Typeflag: tar.TypeDir, Mode: 0o755, ModTime: mt, Uname: "root", Gname: "root"}); err != nil {
					return err
				}
			}
			return nil
		}
		for _, f := range files {
			if err := addDirs(f.name); err != nil {
				return err
			}
			if err := tw.WriteHeader(&tar.Header{Name: "./" + f.name, Typeflag: tar.TypeReg, Mode: f.mode, Size: int64(len(f.data)), ModTime: mt, Uname: "root", Gname: "root"}); err != nil {
				return err
			}
			if _, err := tw.Write(f.data); err != nil {
				return err
			}
		}
		if err := tw.Close(); err != nil {
			return err
		}
		if err := gz.Close(); err != nil {
			return err
		}
	}

	// control.tar.gz
	var ctl bytes.Buffer
	{
		gz, _ := gzip.NewWriterLevel(&ctl, gzip.BestCompression) // only fails for an invalid level
		tw := tar.NewWriter(gz)
		mt := time.Unix(0, 0)
		type member struct {
			n    string
			m    int64
			data string
		}
		members := []member{{"./control", 0o644, control}}
		for _, n := range []string{"postinst", "prerm", "postrm"} {
			b, err := packaging.Files.ReadFile(n)
			if err != nil {
				return err
			}
			members = append(members, member{"./" + n, 0o755, string(b)})
		}
		for _, f := range members {
			if err := tw.WriteHeader(&tar.Header{Name: f.n, Typeflag: tar.TypeReg, Mode: f.m, Size: int64(len(f.data)), ModTime: mt, Uname: "root", Gname: "root"}); err != nil {
				return err
			}
			if _, err := tw.Write([]byte(f.data)); err != nil {
				return err
			}
		}
		if err := tw.Close(); err != nil {
			return err
		}
		if err := gz.Close(); err != nil {
			return err
		}
	}

	var deb bytes.Buffer
	deb.WriteString("!<arch>\n")
	for _, m := range []struct {
		name string
		data []byte
	}{{"debian-binary", []byte("2.0\n")}, {"control.tar.gz", ctl.Bytes()}, {"data.tar.gz", data.Bytes()}} {
		// ar member header: name(16) mtime(12) uid(6) gid(6) mode(8) size(10) "`\n"
		fmt.Fprintf(&deb, "%-16s%-12d%-6d%-6d%-8s%-10d`\n", m.name+"/", 0, 0, 0, "100644", len(m.data))
		deb.Write(m.data)
		if len(m.data)%2 == 1 {
			deb.WriteByte('\n')
		}
	}
	return os.WriteFile(out, deb.Bytes(), 0o644)
}
