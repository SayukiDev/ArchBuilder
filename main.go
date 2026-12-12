// ArchBuilder は GitHub のリリースからパッケージを集めて pacman のリポジトリーを作る。
// 取得元ごとに、Arch のパッケージをそのまま使うか deb を変換して使うかを選ぶ。
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"

	"ArchBuilder/internal/config"
	"ArchBuilder/internal/debconv"
	"ArchBuilder/internal/github"
	"ArchBuilder/internal/pkgutil"
	"ArchBuilder/internal/repo"
)

// version はリリースのビルドで -ldflags "-X main.version=..." から入る。
var version = "dev"

func main() {
	log.SetFlags(0)
	configPath := flag.String("config", "sources.json", "取得元を定義した JSON")
	output := flag.String("output", "", "リポジトリーを作るディレクトリ (設定の output より優先)")
	force := flag.Bool("force", false, "バージョン情報を見ずに全部作り直す")
	showVersion := flag.Bool("version", false, "バージョンを表示して終わる")
	flag.Parse()
	if *showVersion {
		fmt.Println("archbuilder", version)
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, *configPath, *output, *force); err != nil {
		log.Fatalf("error: %v", err)
	}
}

// plan は 1 つの取得元について、リリースを調べた結果。
type plan struct {
	src    *config.Source
	tag    string
	assets []github.Asset
	fp     string
}

func run(ctx context.Context, configPath, output string, force bool) error {
	cfg, err := config.Load(configPath)
	if err != nil {
		return err
	}
	if output != "" {
		cfg.Output = output
	}
	if cfg.Cache == "" {
		base, err := os.UserCacheDir()
		if err != nil {
			return err
		}
		cfg.Cache = filepath.Join(base, "archbuilder")
	}

	// 前回のバージョン情報。読めなければ全部作り直す。
	var prev *versions
	switch {
	case cfg.Versions == "":
		log.Printf("versions is not set: rebuilding everything")
	case force:
		log.Printf("-force: rebuilding everything")
	default:
		if prev, err = loadVersions(ctx, cfg.Versions); err != nil {
			log.Printf("cannot read previous versions, rebuilding everything: %v", err)
			prev = nil
		} else if prev.Fingerprint != repoFingerprint(cfg) {
			log.Printf("repository settings or builder version changed: rebuilding everything")
			prev = nil
		}
	}

	// 各取得元のリリースを調べる。
	client := github.NewClient()
	plans := make([]plan, len(cfg.Sources))
	changed := prev == nil || len(prev.Sources) != len(cfg.Sources)
	for i := range cfg.Sources {
		src := &cfg.Sources[i]
		rel, err := client.Release(ctx, src.Repo, src.Tag)
		if err != nil {
			return err
		}
		wanted := repo.IsPackage
		if src.From == config.FromDeb {
			wanted = debconv.IsPackage
		}
		var assets []github.Asset
		for _, a := range rel.Assets {
			if wanted(a.Name) && src.Match(a.Name) {
				assets = append(assets, a)
			}
		}
		if len(assets) == 0 {
			return fmt.Errorf("%s %s: the release has no %s package", src.Repo, rel.TagName, src.From)
		}
		plans[i] = plan{src, rel.TagName, assets, sourceFingerprint(src, rel.TagName, assets)}
		if old := prev.find(plans[i].fp); old == nil {
			changed = true
			if prev != nil {
				log.Printf("%s %s: changed", src.Repo, rel.TagName)
			}
		} else if !isURL(cfg.Versions) && !filesExist(cfg.Output, old) {
			// 手元の出力先と見比べているときは、ファイルが消えていないかも確かめる。
			changed = true
			log.Printf("%s %s: package files are missing in %s", src.Repo, rel.TagName, cfg.Output)
		}
	}
	if !changed {
		log.Printf("up to date: nothing to build")
		return setOutput("changed", "false")
	}

	var pkgs []*repo.Package
	groups := make([][]*repo.Package, len(plans)) // 取得元ごとのパッケージ
	for i, pl := range plans {
		if list := reuse(cfg.Output, prev.find(pl.fp)); list != nil {
			log.Printf("%s %s: unchanged, reusing %d packages", pl.src.Repo, pl.tag, len(list))
			groups[i] = list
		} else if groups[i], err = fetch(ctx, client, cfg, pl); err != nil {
			return err
		}
		pkgs = append(pkgs, groups[i]...)
	}

	signer := pkgutil.Signer{Key: cfg.GPGKey}
	arches, err := repo.Build(cfg.Output, cfg.Name, pkgs, signer)
	if err != nil {
		return err
	}
	keyFile := filepath.Join(cfg.Output, "key.asc")
	if signer.Enabled() {
		if err := signer.ExportKey(keyFile); err != nil {
			return err
		}
	} else if err := os.Remove(keyFile); err != nil && !os.IsNotExist(err) {
		return err
	}

	next := &versions{Builder: version, Name: cfg.Name, Fingerprint: repoFingerprint(cfg)}
	for i, pl := range plans {
		sv := sourceVersion{Repo: pl.src.Repo, Tag: pl.tag, From: pl.src.From, Fingerprint: pl.fp}
		for _, p := range groups[i] {
			arch := p.Arch()
			if arch == "any" {
				arch = arches[0] // any はすべてのアーキテクチャに置かれるので、その 1 つを記録する
			}
			sv.Packages = append(sv.Packages, packageVersion{
				Name: p.Name(), Version: p.Version(), Arch: p.Arch(),
				File: arch + "/" + p.Filename(), SHA256: p.Sums.SHA256,
			})
		}
		next.Sources = append(next.Sources, sv)
	}
	if err := next.write(filepath.Join(cfg.Output, versionsName)); err != nil {
		return err
	}

	log.Printf("%d packages %v -> %s  ([%s] Server = <URL>/$arch)", len(pkgs), arches, cfg.Output, cfg.Name)
	return setOutput("changed", "true")
}

// fetch は取得元のアセットをダウンロードし、必要なら変換して読む。
func fetch(ctx context.Context, client *github.Client, cfg *config.Config, pl plan) ([]*repo.Package, error) {
	// タグとアセット名は API から来るので、キャッシュの外を指せないよう末尾だけ使う。
	dir := filepath.Join(cfg.Cache, filepath.FromSlash(pl.src.Repo), filepath.Base(pl.tag))
	var pkgs []*repo.Package
	for _, a := range pl.assets {
		file := filepath.Join(dir, filepath.Base(a.Name))
		downloaded, err := client.Download(ctx, a, file)
		if err != nil {
			return nil, err
		}
		state := "cached"
		if downloaded {
			state = "downloaded"
		}
		log.Printf("%s %s: %s (%s)", pl.src.Repo, pl.tag, a.Name, state)
		if pl.src.From == config.FromDeb {
			res, err := debconv.Convert(file, filepath.Join(dir, "converted"), debconv.Options{Depends: pl.src.Depends})
			if err != nil {
				return nil, err
			}
			for _, w := range res.Warnings {
				log.Printf("  warning: %s", w)
			}
			file = res.Path
			log.Printf("  converted to %s", filepath.Base(file))
		}
		p, err := repo.Read(file)
		if err != nil {
			return nil, err
		}
		pkgs = append(pkgs, p)
	}
	return pkgs, nil
}

// localFile は記録にあるパスを出力先の中のパスにする。出力先の外を指すものは ok=false。
func localFile(output string, pv packageVersion) (path string, ok bool) {
	if !filepath.IsLocal(filepath.FromSlash(pv.File)) {
		return "", false
	}
	return filepath.Join(output, filepath.FromSlash(pv.File)), true
}

func filesExist(output string, sv *sourceVersion) bool {
	for _, pv := range sv.Packages {
		path, ok := localFile(output, pv)
		if !ok {
			return false
		}
		if _, err := os.Stat(path); err != nil {
			return false
		}
	}
	return len(sv.Packages) > 0
}

// reuse は前回の記録どおりのパッケージが出力先に揃っていればそれを読んで返す。
// 1 つでも欠けているか中身が違えば nil。
func reuse(output string, sv *sourceVersion) []*repo.Package {
	if sv == nil || len(sv.Packages) == 0 {
		return nil
	}
	var pkgs []*repo.Package
	for _, pv := range sv.Packages {
		path, ok := localFile(output, pv)
		if !ok {
			return nil
		}
		p, err := repo.Read(path)
		if err != nil || p.Sums.SHA256 != pv.SHA256 {
			return nil
		}
		pkgs = append(pkgs, p)
	}
	return pkgs
}

// setOutput は GitHub Actions の中ならステップの出力を書く。
func setOutput(key, value string) error {
	path := os.Getenv("GITHUB_OUTPUT")
	if path == "" {
		return nil
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(f, "%s=%s\n", key, value); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
