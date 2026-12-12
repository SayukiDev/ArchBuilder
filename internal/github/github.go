// Package github は GitHub のリリースを調べてアセットをダウンロードする。
package github

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

type Release struct {
	TagName string  `json:"tag_name"`
	Assets  []Asset `json:"assets"`
}

type Asset struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	// Digest は "sha256:..." の形。古いアセットでは空。
	Digest string `json:"digest"`
	URL    string `json:"browser_download_url"`
}

type Client struct {
	HTTP *http.Client
	// Token は空でもよい (レート制限が厳しくなるだけ)。
	Token string
}

// NewClient は GITHUB_TOKEN / GH_TOKEN があればそれを使う Client を返す。
func NewClient() *Client {
	token := os.Getenv("GITHUB_TOKEN")
	if token == "" {
		token = os.Getenv("GH_TOKEN")
	}
	return &Client{HTTP: http.DefaultClient, Token: token}
}

func (c *Client) get(ctx context.Context, url, accept string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "archbuilder")
	req.Header.Set("Accept", accept)
	// トークンは API にだけ送る (ダウンロードは別ホストへリダイレクトされる)。
	if c.Token != "" && req.URL.Host == "api.github.com" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		resp.Body.Close()
		return nil, fmt.Errorf("GET %s: %s: %s", url, resp.Status, strings.TrimSpace(string(body)))
	}
	return resp, nil
}

// Release は repo ("owner/name") のリリースを返す。tag が空か "latest" なら最新。
func (c *Client) Release(ctx context.Context, repo, tag string) (*Release, error) {
	url := "https://api.github.com/repos/" + repo + "/releases/latest"
	if tag != "" && tag != "latest" {
		url = "https://api.github.com/repos/" + repo + "/releases/tags/" + tag
	}
	resp, err := c.get(ctx, url, "application/vnd.github+json")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var r Release
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return nil, fmt.Errorf("GET %s: %w", url, err)
	}
	return &r, nil
}

// Download はアセットを dest に置く。同じ中身が既にあれば何もしない。
// downloaded は実際に取得したかどうか。
func (c *Client) Download(ctx context.Context, a Asset, dest string) (downloaded bool, err error) {
	if verify(a, dest) == nil {
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return false, err
	}
	resp, err := c.get(ctx, a.URL, "application/octet-stream")
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()

	tmp, err := os.CreateTemp(filepath.Dir(dest), ".download-*")
	if err != nil {
		return false, err
	}
	defer os.Remove(tmp.Name())
	_, err = io.Copy(tmp, resp.Body)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return false, fmt.Errorf("download %s: %w", a.Name, err)
	}
	if err := verify(a, tmp.Name()); err != nil {
		return false, fmt.Errorf("download %s: %w", a.Name, err)
	}
	return true, os.Rename(tmp.Name(), dest)
}

// verify は path の大きさと (あれば) SHA-256 がアセットと合うかを確かめる。
func verify(a Asset, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if st.Size() != a.Size {
		return fmt.Errorf("size is %d, want %d", st.Size(), a.Size)
	}
	want, ok := strings.CutPrefix(a.Digest, "sha256:")
	if !ok {
		return nil
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); !strings.EqualFold(got, want) {
		return fmt.Errorf("sha256 is %s, want %s", got, want)
	}
	return nil
}
