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
	showVersion := flag.Bool("version", false, "バージョンを表示して終わる")
	flag.Parse()
	if *showVersion {
		fmt.Println("archbuilder", version)
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, *configPath, *output); err != nil {
		log.Fatalf("error: %v", err)
	}
}

func run(ctx context.Context, configPath, output string) error {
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

	var pkgs []*repo.Package
	client := github.NewClient()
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
		// アセット名は API から来るので、キャッシュの外を指せないよう末尾だけ使う。
		dir := filepath.Join(cfg.Cache, filepath.FromSlash(src.Repo), filepath.Base(rel.TagName))
		found := 0
		for _, a := range rel.Assets {
			if !wanted(a.Name) || !src.Match(a.Name) {
				continue
			}
			found++
			file := filepath.Join(dir, filepath.Base(a.Name))
			downloaded, err := client.Download(ctx, a, file)
			if err != nil {
				return err
			}
			state := "cached"
			if downloaded {
				state = "downloaded"
			}
			log.Printf("%s %s: %s (%s)", src.Repo, rel.TagName, a.Name, state)
			if src.From == config.FromDeb {
				res, err := debconv.Convert(file, filepath.Join(dir, "converted"), debconv.Options{Depends: src.Depends})
				if err != nil {
					return err
				}
				for _, w := range res.Warnings {
					log.Printf("  warning: %s", w)
				}
				file = res.Path
				log.Printf("  converted to %s", filepath.Base(file))
			}
			p, err := repo.Read(file)
			if err != nil {
				return err
			}
			pkgs = append(pkgs, p)
		}
		if found == 0 {
			return fmt.Errorf("%s %s: the release has no %s package", src.Repo, rel.TagName, src.From)
		}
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

	log.Printf("%d packages %v -> %s  ([%s] Server = <URL>/$arch)", len(pkgs), arches, cfg.Output, cfg.Name)
	return nil
}
