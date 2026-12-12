# ArchBuilder

GitHub のリリースからパッケージを集めて、pacman のリポジトリーを作るツールです。
取得元ごとに、リリースにある Arch のパッケージをそのまま使うか、deb を変換して使うかを選べます。

> [!NOTE]
> これは自分のパッケージを管理しやすくために作った**個人用のツール**です。
> 自分の用途で必要な範囲しか実装・確認しておらず、設定の形式や出力の配置は予告なく変わります。
> サポートや互換性の保証はありません。使う場合は自己責任でお願いします。

## 使い方

[リリース](https://github.com/SayukiDev/ArchBuilder/releases)に Linux 用のバイナリ (`archbuilder-linux-amd64` / `archbuilder-linux-arm64`) があります。
ソースから動かす場合は Go が必要です。
どちらでも `repo-add` などの Arch のツールは要りません (署名するときだけ `gpg` が要ります)。

```sh
cp sources.json.example sources.json   # 取得元を書く
go run .                               # public/ にリポジトリーができる (バイナリなら ./archbuilder-linux-amd64)
```

| オプション | 既定値 | 内容 |
|---|---|---|
| `-config` | `sources.json` | 取得元を定義した JSON |
| `-output` | (設定の `output`) | リポジトリーを作るディレクトリ |
| `-force` | | バージョン情報を見ずに全部作り直す |
| `-version` | | バージョンを表示して終わる |

環境変数 `GITHUB_TOKEN` か `GH_TOKEN` があれば GitHub の API に使います。
なくても動きますが、レート制限が厳しくなります。

できあがるのは次の形です。

```
public/
  versions.json
  x86_64/   <name>.db  <name>.files  *.pkg.tar.zst
  aarch64/  <name>.db  <name>.files  *.pkg.tar.zst
```

利用する側は `/etc/pacman.conf` にこう書きます。

```ini
[<name>]
SigLevel = Optional TrustAll
Server = https://example.com/$arch
```

署名している場合は `SigLevel` の行を外し、`key.asc` を `pacman-key --add` と `pacman-key --lsign-key` で信頼させます。

## 設定

```json
{
  "output": "public",
  "cache": "",
  "versions": "public/versions.json",
  "gpg_key": "",
  "name": "example",
  "sources": [
    { "repo": "owner/project", "tag": "latest", "from": "arch" },
    { "repo": "owner/deb-only-project", "tag": "v1.0.0", "from": "deb", "depends": ["glibc", "gtk4"] }
  ]
}
```

| キー | 内容 |
|---|---|
| `output` | リポジトリーを作るディレクトリ。既定は `public` |
| `cache` | ダウンロードしたパッケージの置き場。空なら `~/.cache/archbuilder` |
| `versions` | 前回のバージョン情報の場所 (ファイルのパスか URL)。空なら毎回すべて作り直す。下の「バージョン情報」を参照 |
| `gpg_key` | 鍵の ID かメールアドレス。指定するとパッケージとデータベースに署名し、公開鍵を `key.asc` に書き出す |
| `name` | リポジトリー名 (`pacman.conf` の `[name]`) |
| `sources[].repo` | 取得元のリポジトリー (`owner/name`) |
| `sources[].tag` | 取得するリリースのタグ。空か `latest` なら最新 |
| `sources[].from` | `arch` (既定) は `.pkg.tar.*` をそのまま、`deb` は `.deb` を変換して使う |
| `sources[].depends` | `from` が `deb` のときに付ける依存関係 (Arch のパッケージ名) |
| `sources[].include` / `exclude` | アセット名に当てる正規表現 |

知っておくとよい挙動:

- リポジトリーに入るのは 1 つの取得元につき 1 つのリリースだけです。前の版は実行のたびに出力先から消えます。
- 同じ名前のパッケージが複数の取得元から来るとエラーで止まります。
- `<name>.db` はシンボリックリンクではなく実ファイルです (静的ホスティングでも動くようにするため)。

## バージョン情報

リポジトリーを作るたびに、何を入れたかを出力先の `versions.json` に書きます。
取得元ごとのタグと、パッケージの名前・バージョン・アーキテクチャ・ファイル・SHA-256 が入ります。

設定の `versions` にこのファイルの場所を書くと、次の実行で自動的に見比べます。

- **何も変わっていなければ何もしません。** 出力先には触らず、そのまま終わります。
- **一部だけ変わっていれば、その取得元だけ取り直します。** 変わっていない取得元は、出力先に残っているパッケージをそのまま使います (出力先にない場合は取り直します)。
- **`versions` を書かなければ、毎回すべて作り直します。** `-force` を付けたときも同じです。

「変わった」と見なすのは、リリースのタグ、アセットの名前・大きさ・ハッシュ、その取得元の設定のどれかが違うときです。
リポジトリー名、`gpg_key`、ArchBuilder 自体のバージョンが変わったときは、すべて作り直します。
前回のファイルが読めないとき (初回など) も、すべて作り直します。

場所は使い方に合わせて書きます。

| 使い方 | `versions` |
|---|---|
| 手元で同じ出力先に作り続ける | `public/versions.json` (出力先の中のファイル) |
| GitHub Pages に公開する | `https://<owner>.github.io/<repo>/versions.json` (公開済みのもの) |

## deb からの変換

`"from": "deb"` にすると、deb を `.pkg.tar.zst` に作り直します。

- **依存関係は引き継ぎません。** Debian と Arch でパッケージ名が違うためです。`depends` に Arch の名前で書いてください。
- **インストールスクリプト (`postinst` など) は変換しません。** あると警告が出ます。
- **ファイルは Arch の配置に移します。** `/bin`・`/sbin`・`/usr/sbin` は `/usr/bin` へ、`/lib`・`/lib64` は `/usr/lib` へ、`/usr/lib/x86_64-linux-gnu/` などは `/usr/lib/` へ移します。
- **バージョンは pacman の形に直します。** 例: `1.0-2ubuntu1` → `1.0_2ubuntu1-1`
- **`.MTREE` は入りません。** インストールはできますが、`pacman -Qkk` での検証はできません。
- 同じ deb と同じ設定からは、毎回同じバイト列のパッケージができます。

## GitHub Actions

他のリポジトリーから呼び出せるワークフローがあります。
ArchBuilder のリリースからバイナリを取得し、呼び出し側の `sources.json` を読んでリポジトリーを作り、GitHub Pages に公開します。

1. 呼び出し側のリポジトリーに `sources.json` を置く
2. Settings > Pages > Source を「GitHub Actions」にする
3. 次のワークフローを置く

```yaml
name: Package repository
on:
  workflow_dispatch:
  schedule:
    - cron: "0 * * * *"
jobs:
  repo:
    uses: SayukiDev/ArchBuilder/.github/workflows/build-repo.yml@master
    permissions:
      contents: read
      pages: write
      id-token: write
    # 署名する場合 (sources.json の gpg_key も書く)
    # secrets:
    #   gpg_private_key: ${{ secrets.GPG_PRIVATE_KEY }}
```

| 名前 | 種類 | 既定値 | 内容 |
|---|---|---|---|
| `config` | 入力 | `sources.json` | 取得元の JSON のパス |
| `deploy` | 入力 | `true` | `false` ならアーティファクトを作るだけで公開しない |
| `force` | 入力 | `false` | `true` なら `versions` を見ずに全部作り直して公開する |
| `builder_repository` | 入力 | `SayukiDev/ArchBuilder` | ArchBuilder の取得元 |
| `builder_version` | 入力 | `latest` | 使う ArchBuilder のリリースのタグ |
| `gpg_private_key` | シークレット | なし | 署名用の秘密鍵 (パスフレーズなし) |
| `token` | シークレット | なし | 非公開リポジトリーから集めるときだけ必要 |

`sources.json` の `versions` に公開先の `versions.json` の URL を書いておくと、取得元に変更がないときはビルドも公開もせずに終わります。
作り直したかどうかは出力 `changed` (`true` / `false`) で、公開先の URL は出力 `page_url` で受け取れます。

ワークフローでは設定の `output` は使われず、作ったものがそのまま Pages のルートになります
(`Server = https://<owner>.github.io/<repo>/$arch`)。

## リリース

`v*` のタグを push すると、`.github/workflows/release.yml` がテストとビルドをしてリリースを作ります。

```sh
git tag v0.1.0 && git push origin v0.1.0
```

## ライセンス

[GNU Affero General Public License v3.0](LICENSE) (AGPL-3.0-only)
