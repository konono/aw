# Official Prebuilt Images

aw は公式のプレビルドコンテナイメージを GHCR (GitHub Container Registry) で配布しています。プレビルドイメージを使うと、初回起動時のビルド時間（数分〜10分）が不要になり、pull のみ（数十秒）で環境が使えます。

## 利用方法

デフォルトでは、aw は自動的に公式イメージの利用を試みます。プロファイルに `image:` や `dockerfile:` が設定されておらず、イメージ作成が必要なカスタマイズもない場合、公式イメージが pull されます。`packages:` やワークスペースの `packages.txt` だけなら公式イメージを使い、起動時に不足する OS パッケージをインストールします。

```bash
# 特別な設定なしで使える
aw claude
```

公式イメージが利用できない場合（未公開、ネットワークエラーなど）は、従来通りテンプレートからのローカルビルドにフォールバックします。

## イメージ命名規則

ツール別 × OS 別にイメージが用意されています:

```
ghcr.io/konono/aw-<tool>:<version>-<os>

# 例:
ghcr.io/konono/aw-claude:7.2.0-debian12
ghcr.io/konono/aw-claude:7.2.0-debian13
ghcr.io/konono/aw-claude:7.2.0-ubi9
ghcr.io/konono/aw-codex:7.2.0-ubuntu2604
ghcr.io/konono/aw-cursor:7.2.0-ubi10
ghcr.io/konono/aw-antigravity:7.2.0-debian13
```

ツール: `claude`, `codex`, `opencode`, `cursor`, `antigravity`
OS: `debian13`（デフォルト）, `debian12`, `ubuntu2604`, `ubi9`, `ubi10`

### タグ体系

| タグ | 説明 |
|------|------|
| `<version>-debian13` | バージョン + OS 固定 (e.g. `7.2.0-debian13`) |
| `<version>` | バージョン固定、デフォルト OS |
| `debian13` | 最新版 + OS 固定 |
| `latest` | 最新版 + デフォルト OS |
| `<version>-debian13-amd64` | arch 固定 |
| `<version>-debian13-arm64` | arch 固定 |

デフォルト OS は v7.2 で `debian12` から `debian13` に変わりました。`<version>` と `latest` は、それ以降のリリースでは debian13 のイメージを指します。

Multi-arch manifest list により、`docker pull` / `podman pull` 時にホストのアーキテクチャが自動選択されます。

## image_pull_policy

プロファイルで公式イメージの動作を制御できます:

```yaml
profiles:
  claude:
    launch: claude
    image_pull_policy: auto  # デフォルト
```

| 値 | 動作 |
|----|------|
| `auto` | ローカルにあれば使う、なければ pull、失敗したらビルド |
| `always` | 毎回 pull（CI やセキュリティパッチ適用確認向け） |
| `never` | pull しない、ローカルのみ |
| `build` | 公式イメージを使わず、常にテンプレートからビルド |

## 公式イメージが使われない場合

以下のいずれかに該当すると、公式イメージをスキップしてテンプレートからビルドします:

- `image:` が設定されている（カスタムイメージ優先）
- `dockerfile:` が設定されている（カスタム Dockerfile 優先）
- `build_env:` でビルド引数が設定されている
- `ca_cert:` で CA 証明書が設定されている
- `container_user:` が `agent` 以外に設定されている
- `kubernetes.session_log: true` が設定されている（pty-logger が必要なため）
- `image_pull_policy: build` が設定されている

`packages:` とワークスペースの `packages.txt` は対象外です。通常の起動では公式イメージを使い、足りない OS パッケージを起動時にインストールします。`aw build` ではテンプレートからビルドしてパッケージをイメージに焼き込みます。

> **Note:** gh CLI と mise は公式イメージを含む全イメージにプリインストールされています。`gh_token: true` はカスタムビルドのトリガーにはなりません — 実行時の `GITHUB_TOKEN` 環境変数注入のみを制御します。

## カスタマイズが必要な場合

CA 証明書などイメージへの焼き込みが必要な設定がある場合は、テンプレートからのビルドが自動的に選択されます:

```yaml
profiles:
  claude-custom:
    launch: claude
    ca_cert: ~/certs/corp-ca.pem
    # → 公式イメージは使われず、テンプレートからビルド
```

追加パッケージだけなら公式イメージのまま使えます:

```yaml
profiles:
  claude-tools:
    launch: claude
    packages:
      - jq
      - tree
    # → 公式イメージを使い、起動時に jq と tree をインストール
```

または `image_pull_policy: build` で明示的にビルドを強制できます:

```yaml
profiles:
  claude-dev:
    launch: claude
    image_pull_policy: build
```
