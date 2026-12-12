// Package pkgutil はパッケージの読み書きで共通に使う部品。
package pkgutil

import (
	"compress/gzip"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/klauspost/compress/zstd"
	"github.com/ulikunitz/xz"
)

// Decompress は name の拡張子に合わせて r を展開する。圧縮されていなければそのまま返す。
func Decompress(name string, r io.Reader) (io.ReadCloser, error) {
	switch {
	case strings.HasSuffix(name, ".zst"):
		d, err := zstd.NewReader(r)
		if err != nil {
			return nil, err
		}
		return d.IOReadCloser(), nil
	case strings.HasSuffix(name, ".xz"):
		d, err := xz.NewReader(r)
		if err != nil {
			return nil, err
		}
		return io.NopCloser(d), nil
	case strings.HasSuffix(name, ".gz"):
		return gzip.NewReader(r)
	case strings.HasSuffix(name, ".tar"):
		return io.NopCloser(r), nil
	}
	return nil, fmt.Errorf("%s: unsupported compression", name)
}

type Sums struct {
	Size   int64
	MD5    string
	SHA256 string
}

func SumFile(path string) (Sums, error) {
	f, err := os.Open(path)
	if err != nil {
		return Sums{}, err
	}
	defer f.Close()
	m, s := md5.New(), sha256.New()
	n, err := io.Copy(io.MultiWriter(m, s), f)
	if err != nil {
		return Sums{}, err
	}
	return Sums{Size: n, MD5: hex.EncodeToString(m.Sum(nil)), SHA256: hex.EncodeToString(s.Sum(nil))}, nil
}

// CopyFile は src を dst に写す。dst が同じ大きさ・同じ中身なら触らない。
func CopyFile(src, dst string, want Sums) error {
	if st, err := os.Stat(dst); err == nil && st.Size() == want.Size {
		if got, err := SumFile(dst); err == nil && got.SHA256 == want.SHA256 {
			return nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".copy-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = io.Copy(tmp, in)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dst)
}

// Signer は gpg で署名する。Key が空なら何もしない。
type Signer struct{ Key string }

func (s Signer) Enabled() bool { return s.Key != "" }

func (s Signer) run(args ...string) error {
	args = append([]string{"--batch", "--yes", "--local-user", s.Key}, args...)
	if out, err := exec.Command("gpg", args...).CombinedOutput(); err != nil {
		return fmt.Errorf("gpg %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Detach は file のバイナリ分離署名を sig に書く (pacman の .sig)。
func (s Signer) Detach(file, sig string) error {
	return s.run("--output", sig, "--detach-sign", file)
}

// ExportKey は公開鍵を ASCII で out に書く。
func (s Signer) ExportKey(out string) error {
	return s.run("--output", out, "--armor", "--export", s.Key)
}
