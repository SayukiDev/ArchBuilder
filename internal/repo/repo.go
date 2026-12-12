// Package repo は pacman のリポジトリー (repo-add 相当) を作る。
//
//	<dir>/<arch>/<repo>.db, <repo>.files, パッケージ本体
package repo

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"ArchBuilder/internal/pkgutil"
)

// IsPackage はファイル名が Arch のパッケージかを返す。
func IsPackage(name string) bool { return pkgExt(name) != "" }

func pkgExt(name string) string {
	for _, ext := range []string{".pkg.tar.zst", ".pkg.tar.xz", ".pkg.tar.gz", ".pkg.tar"} {
		if strings.HasSuffix(name, ext) {
			return ext
		}
	}
	return ""
}

// Package は 1 つのパッケージファイルから読んだ情報。
type Package struct {
	Path  string
	Info  map[string][]string // .PKGINFO
	Files []string            // 中のファイル (ドットファイルを除く)
	Sums  pkgutil.Sums
}

func (p *Package) first(key string) string {
	if v := p.Info[key]; len(v) > 0 {
		return v[0]
	}
	return ""
}

func (p *Package) Name() string    { return p.first("pkgname") }
func (p *Package) Version() string { return p.first("pkgver") }
func (p *Package) Arch() string    { return p.first("arch") }

// Filename はリポジトリーに置くときの名前 (name-version-arch.pkg.tar.*)。
func (p *Package) Filename() string {
	return fmt.Sprintf("%s-%s-%s%s", p.Name(), p.Version(), p.Arch(), pkgExt(p.Path))
}

// Read はパッケージファイルを読む。
func Read(path string) (*Package, error) {
	p := &Package{Path: path}
	var err error
	if p.Sums, err = pkgutil.SumFile(path); err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	zr, err := pkgutil.Decompress(path, bufio.NewReader(f))
	if err != nil {
		return nil, err
	}
	defer zr.Close()

	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		name := strings.TrimPrefix(h.Name, "./")
		switch {
		case name == ".PKGINFO":
			if p.Info, err = parseInfo(tr); err != nil {
				return nil, fmt.Errorf("%s: .PKGINFO: %w", path, err)
			}
		case name != "" && !strings.HasPrefix(name, "."):
			p.Files = append(p.Files, name)
		}
	}
	if p.Info == nil {
		return nil, fmt.Errorf("%s: no .PKGINFO", path)
	}
	for _, key := range []string{"pkgname", "pkgver", "arch"} {
		if v := p.first(key); v == "" || strings.ContainsAny(v, "/ ") {
			return nil, fmt.Errorf("%s: .PKGINFO has invalid %s %q", path, key, v)
		}
	}
	return p, nil
}

func parseInfo(r io.Reader) (map[string][]string, error) {
	info := map[string][]string{}
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "#") {
			continue
		}
		if k, v, ok := strings.Cut(line, " = "); ok {
			info[strings.TrimSpace(k)] = append(info[strings.TrimSpace(k)], v)
		}
	}
	return info, sc.Err()
}

// desc は repo-add と同じ並びの desc エントリを返す。
func (p *Package) desc() []byte {
	var b bytes.Buffer
	put := func(key string, vals ...string) {
		if len(vals) == 0 || vals[0] == "" {
			return
		}
		fmt.Fprintf(&b, "%%%s%%\n%s\n\n", key, strings.Join(vals, "\n"))
	}
	put("FILENAME", p.Filename())
	put("NAME", p.Name())
	put("BASE", p.first("pkgbase"))
	put("VERSION", p.Version())
	put("DESC", p.first("pkgdesc"))
	put("GROUPS", p.Info["group"]...)
	put("CSIZE", strconv.FormatInt(p.Sums.Size, 10))
	put("ISIZE", p.first("size"))
	put("SHA256SUM", p.Sums.SHA256)
	put("URL", p.first("url"))
	put("LICENSE", p.Info["license"]...)
	put("ARCH", p.Arch())
	put("BUILDDATE", p.first("builddate"))
	put("PACKAGER", p.first("packager"))
	put("REPLACES", p.Info["replaces"]...)
	put("CONFLICTS", p.Info["conflict"]...)
	put("PROVIDES", p.Info["provides"]...)
	put("DEPENDS", p.Info["depend"]...)
	put("OPTDEPENDS", p.Info["optdepend"]...)
	put("MAKEDEPENDS", p.Info["makedepend"]...)
	put("CHECKDEPENDS", p.Info["checkdepend"]...)
	return b.Bytes()
}

func (p *Package) files() []byte {
	return []byte("%FILES%\n" + strings.Join(p.Files, "\n") + "\n")
}

func (p *Package) buildTime() time.Time {
	n, _ := strconv.ParseInt(p.first("builddate"), 10, 64)
	return time.Unix(n, 0)
}

// database は .db (withFiles なら .files) の tar.gz を作る。
func database(pkgs []*Package, withFiles bool) ([]byte, error) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	add := func(name string, mode int64, t time.Time, data []byte) error {
		h := &tar.Header{Name: name, Mode: mode, ModTime: t, Size: int64(len(data)), Typeflag: tar.TypeReg, Format: tar.FormatPAX}
		if strings.HasSuffix(name, "/") {
			h.Typeflag = tar.TypeDir
		}
		if err := tw.WriteHeader(h); err != nil {
			return err
		}
		_, err := tw.Write(data)
		return err
	}
	for _, p := range pkgs {
		dir, t := p.Name()+"-"+p.Version()+"/", p.buildTime()
		if err := add(dir, 0o755, t, nil); err != nil {
			return nil, err
		}
		if err := add(dir+"desc", 0o644, t, p.desc()); err != nil {
			return nil, err
		}
		if withFiles {
			if err := add(dir+"files", 0o644, t, p.files()); err != nil {
				return nil, err
			}
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Build は dir の下にアーキテクチャごとのリポジトリーを作り、アーキテクチャの一覧を返す。
// arch=any のパッケージはすべてのアーキテクチャに入れる。
// 一覧にないパッケージファイルは消す。
func Build(dir, name string, pkgs []*Package, signer pkgutil.Signer) ([]string, error) {
	byArch := map[string][]*Package{}
	var anyPkgs []*Package
	for _, p := range pkgs {
		if p.Arch() == "any" {
			anyPkgs = append(anyPkgs, p)
		} else {
			byArch[p.Arch()] = append(byArch[p.Arch()], p)
		}
	}
	if len(byArch) == 0 && len(anyPkgs) > 0 {
		byArch["x86_64"] = nil
	}
	var arches []string
	for arch := range byArch {
		arches = append(arches, arch)
	}
	sort.Strings(arches)

	for _, arch := range arches {
		list := append(byArch[arch], anyPkgs...)
		sort.Slice(list, func(i, j int) bool { return list[i].Name() < list[j].Name() })
		for i := 1; i < len(list); i++ {
			if list[i].Name() == list[i-1].Name() {
				return nil, fmt.Errorf("arch %s: package %s comes from both %s and %s",
					arch, list[i].Name(), list[i-1].Path, list[i].Path)
			}
		}
		if err := buildArch(filepath.Join(dir, arch), name, list, signer); err != nil {
			return nil, fmt.Errorf("arch %s: %w", arch, err)
		}
	}
	return arches, nil
}

func buildArch(dir, repo string, pkgs []*Package, signer pkgutil.Signer) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	keep := map[string]bool{}
	for _, p := range pkgs {
		dst := filepath.Join(dir, p.Filename())
		if err := pkgutil.CopyFile(p.Path, dst, p.Sums); err != nil {
			return err
		}
		keep[p.Filename()] = true
		if signer.Enabled() {
			if err := signer.Detach(dst, dst+".sig"); err != nil {
				return err
			}
			keep[p.Filename()+".sig"] = true
		}
	}
	// 古いパッケージと署名を消す。
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		name := e.Name()
		if (IsPackage(name) || IsPackage(strings.TrimSuffix(name, ".sig"))) && !keep[name] {
			if err := os.Remove(filepath.Join(dir, name)); err != nil {
				return err
			}
		}
	}

	for _, kind := range []string{"db", "files"} {
		data, err := database(pkgs, kind == "files")
		if err != nil {
			return err
		}
		// 本来 <repo>.db は <repo>.db.tar.gz へのシンボリックリンクだが、
		// 静的ホスティングではリンクを置けないので同じ中身のファイルにする。
		for _, name := range []string{repo + "." + kind + ".tar.gz", repo + "." + kind} {
			path := filepath.Join(dir, name)
			if err := os.WriteFile(path, data, 0o644); err != nil {
				return err
			}
			if signer.Enabled() {
				if err := signer.Detach(path, path+".sig"); err != nil {
					return err
				}
			} else if err := os.Remove(path + ".sig"); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
	}
	return nil
}
