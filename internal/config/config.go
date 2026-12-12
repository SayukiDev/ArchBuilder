// Package config は取得元とリポジトリーの出力先を定義する JSON を読む。
package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
)

type Config struct {
	// Output はリポジトリーを作るディレクトリ。アーキテクチャごとのディレクトリがこの下にできる。
	Output string `json:"output"`
	// Cache はダウンロードしたパッケージの置き場。空ならユーザーのキャッシュディレクトリ。
	Cache string `json:"cache"`
	// Versions は前回のバージョン情報 (出力先に書かれる versions.json) の場所。ファイルのパスか URL。
	// 指定すると、変わっていない取得元は作り直さず、何も変わっていなければ何もしない。
	// 空なら毎回すべて作り直す。
	Versions string `json:"versions"`
	// GPGKey を指定すると gpg でパッケージとデータベースに署名する。
	GPGKey string `json:"gpg_key"`
	// Name は pacman.conf の [name] になるリポジトリー名。
	Name    string   `json:"name"`
	Sources []Source `json:"sources"`
}

const (
	FromArch = "arch"
	FromDeb  = "deb"
)

type Source struct {
	// Repo は "owner/name"。
	Repo string `json:"repo"`
	// Tag は取得するリリースのタグ。空か "latest" なら最新のリリース。
	Tag string `json:"tag"`
	// From はリリースのどのアセットを使うか。
	// "arch" (既定) は Arch のパッケージをそのまま、"deb" は deb を変換して使う。
	From string `json:"from"`
	// Depends は From が "deb" のときに付ける依存関係 (Arch のパッケージ名)。
	Depends []string `json:"depends"`
	// Include / Exclude はアセット名に当てる正規表現。
	Include string `json:"include"`
	Exclude string `json:"exclude"`

	include, exclude *regexp.Regexp
}

// Match はアセット名がこの取得元の絞り込みを通るかを返す。
func (s *Source) Match(name string) bool {
	if s.include != nil && !s.include.MatchString(name) {
		return false
	}
	if s.exclude != nil && s.exclude.MatchString(name) {
		return false
	}
	return true
}

func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	c := &Config{
		Output: "public",
		Name:   "custom",
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(c); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if len(c.Sources) == 0 {
		return nil, fmt.Errorf("%s: sources is empty", path)
	}
	if c.Name == "" || strings.ContainsAny(c.Name, "/\\ ") {
		return nil, fmt.Errorf("%s: invalid name %q", path, c.Name)
	}
	for i := range c.Sources {
		s := &c.Sources[i]
		if owner, name, ok := strings.Cut(s.Repo, "/"); !ok || owner == "" || name == "" || strings.Contains(name, "/") {
			return nil, fmt.Errorf("%s: sources[%d].repo must be \"owner/name\", got %q", path, i, s.Repo)
		}
		switch s.From {
		case "":
			s.From = FromArch
		case FromArch, FromDeb:
		default:
			return nil, fmt.Errorf("%s: sources[%d].from must be %q or %q, got %q", path, i, FromArch, FromDeb, s.From)
		}
		if len(s.Depends) > 0 && s.From != FromDeb {
			return nil, fmt.Errorf("%s: sources[%d].depends is only for \"from\": %q", path, i, FromDeb)
		}
		if s.Include != "" {
			if s.include, err = regexp.Compile(s.Include); err != nil {
				return nil, fmt.Errorf("%s: sources[%d].include: %w", path, i, err)
			}
		}
		if s.Exclude != "" {
			if s.exclude, err = regexp.Compile(s.Exclude); err != nil {
				return nil, fmt.Errorf("%s: sources[%d].exclude: %w", path, i, err)
			}
		}
	}
	return c, nil
}
