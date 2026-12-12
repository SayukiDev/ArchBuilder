package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"ArchBuilder/internal/config"
	"ArchBuilder/internal/github"
)

// versionsName は出力先に書くバージョン情報のファイル名。
const versionsName = "versions.json"

// versions はリポジトリーに何が入っているかの記録。
// 次の実行でこれと見比べ、変わっていない取得元は作り直さない。
type versions struct {
	Builder     string `json:"builder"`
	Name        string `json:"name"`
	GeneratedAt string `json:"generated_at"`
	// Fingerprint はリポジトリー全体に効く設定 (名前、署名の鍵、ビルダーの版) の要約。
	Fingerprint string          `json:"fingerprint"`
	Sources     []sourceVersion `json:"sources"`
}

type sourceVersion struct {
	Repo string `json:"repo"`
	Tag  string `json:"tag"`
	From string `json:"from"`
	// Fingerprint は取得元の設定と、使ったアセットの名前・大きさ・ハッシュの要約。
	Fingerprint string           `json:"fingerprint"`
	Packages    []packageVersion `json:"packages"`
}

type packageVersion struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Arch    string `json:"arch"`
	// File は出力先からの相対パス (例: x86_64/foo-1.0-1-x86_64.pkg.tar.zst)。
	File   string `json:"file"`
	SHA256 string `json:"sha256"`
}

// find は同じ要約を持つ取得元の記録を返す。
func (v *versions) find(fingerprint string) *sourceVersion {
	if v == nil {
		return nil
	}
	for i := range v.Sources {
		if v.Sources[i].Fingerprint == fingerprint {
			return &v.Sources[i]
		}
	}
	return nil
}

func isURL(s string) bool {
	return strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://")
}

// loadVersions は前回のバージョン情報をファイルか URL から読む。
func loadVersions(ctx context.Context, location string) (*versions, error) {
	var data []byte
	if isURL(location) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, location, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "archbuilder")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("GET %s: %s", location, resp.Status)
		}
		if data, err = io.ReadAll(io.LimitReader(resp.Body, 16<<20)); err != nil {
			return nil, err
		}
	} else {
		var err error
		if data, err = os.ReadFile(location); err != nil {
			return nil, err
		}
	}
	v := &versions{}
	if err := json.Unmarshal(data, v); err != nil {
		return nil, fmt.Errorf("%s: %w", location, err)
	}
	return v, nil
}

func (v *versions) write(path string) error {
	v.GeneratedAt = time.Now().UTC().Format(time.RFC3339)
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

func fingerprint(v any) string {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err) // 文字列と数値だけの構造体なので起きない
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func repoFingerprint(cfg *config.Config) string {
	return fingerprint(struct{ Builder, Name, GPGKey string }{version, cfg.Name, cfg.GPGKey})
}

// sourceFingerprint は取得元の設定と選んだアセットの要約を返す。
// タグが同じでもアセットが差し替えられていれば変わる。
func sourceFingerprint(src *config.Source, tag string, assets []github.Asset) string {
	type asset struct {
		Name   string
		Size   int64
		Digest string
	}
	list := make([]asset, len(assets))
	for i, a := range assets {
		list[i] = asset{a.Name, a.Size, a.Digest}
	}
	return fingerprint(struct {
		Repo, Tag, From, Include, Exclude string
		Depends                           []string
		Assets                            []asset
	}{src.Repo, tag, src.From, src.Include, src.Exclude, src.Depends, list})
}
