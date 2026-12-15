# カスタム Dockerfile ガイド

`dockerfile` フィールドでカスタム Dockerfile を指定すると、通常の `docker build` と同じ感覚でイメージをカスタマイズできます。Dockerfile が置かれた**ディレクトリ全体**がビルドコンテキストになるため、`COPY` で同じディレクトリ内のファイルを自由に参照できます。

## 設定例

```yaml
profiles:
  playwright:
    environment: container
    launch: claude
    dockerfile: playwright-docker/Dockerfile  # git ルートからの相対パス
```

## aw-init.sh — 共通初期化スクリプト

aw はコンテナ起動時に `/aw-init.sh` を自動的にマウントします（最新版で上書き）。組み込み Dockerfile ではビルド時にもイメージに COPY されるため `docker run` 単体でも動作しますが、カスタム Dockerfile は **aw 経由での起動が前提** です。このスクリプトをカスタム entrypoint で `source` するだけで、aw のランタイムセットアップが全て行われます:

- UID マッピング（`/etc/passwd` 動的注入）
- SSH 鍵のコピーとパーミッション修正
- Git credential helper のセットアップ
- ツール設定のシンボリンク
- シェル環境（`.aw_env.sh`, `.bashrc`, `.bash_profile`）の生成

`packages.txt` またはプロファイルの `packages:` で OS パッケージを指定した場合、`aw-init.sh` は起動時に `apt-get` または `dnf` で不足分をインストールします。カスタムイメージにどちらもない場合は、対象パッケージ名と対処を表示して起動を停止します。Alpine などを使う場合は、必要なパッケージをカスタム Dockerfile でインストールしたうえで、`packages.txt` または `packages:` からその指定を外してください。共有ワークスペースの `packages.txt` は、そのワークスペースで起動する他のプロファイルにも適用されます。別の方法として、`apt-get` または `dnf` を使えるベースイメージに変更できます。

### カスタム entrypoint のテンプレート

```bash
#!/bin/bash
set -e

# aw の共通セットアップ（SSH, git, UID修正 等）
. /aw-init.sh

# ここに独自のセットアップ処理を記述
# 例: npm install, Playwright ブラウザインストール 等

# auto_deps_install: true を使う場合は MISE_CMD を定義してから aw-deps.sh を source
if [ "${AW_AUTO_DEPS_INSTALL:-}" = "1" ] && [ -f /aw-deps.sh ]; then
  MISE_CMD="export HOME=$AW_HOME && export MISE_DATA_DIR=$AW_HOME/.local/share/mise && export MISE_CONFIG_DIR=$AW_HOME/.config/mise && export MISE_TRUSTED_CONFIG_PATHS=$AW_WORKSPACE && export MISE_YES=1"
  . /aw-deps.sh
  aw_install_deps
fi

# 最後に aw_exec で起動（HOME/BASH_ENV を正しく設定して exec）
aw_exec "$@"
```

### aw-init.sh が提供する環境変数と関数

| 名前 | 種別 | 説明 |
|------|------|------|
| `$AW_HOME` | 変数 | コンテナユーザーのホームディレクトリ |
| `$AW_USER` | 変数 | コンテナユーザー名 |
| `$AW_WORKSPACE` | 変数 | ワークスペースパス（`HOST_WORKSPACE` から導出、デフォルト `/workspace`） |
| `aw_log` | 関数 | `[aw:entrypoint]` プレフィックス付きログ出力 |
| `run_as_user` | 関数 | コンテナユーザーとしてコマンド実行 |
| `aw_exec` | 関数 | 正しい環境でコマンドを exec |

## Dockerfile の最小要件

カスタム Dockerfile には以下の2行が必要です:

```dockerfile
RUN useradd -m -s /bin/bash agent && \
    echo 'ALL ALL=(ALL) NOPASSWD:ALL' >> /etc/sudoers
```

- **ユーザー作成**: ホームディレクトリ付きのユーザーを作成
- **sudoers**: aw は `--user UID:GID --group-add 0` でコンテナを実行するため、UID ベースの sudo が必要

## 例: Playwright 対応コンテナ

このリポジトリには `playwright-docker/` ディレクトリに実例があります:

> **Note:** カスタム Dockerfile の中身に `aw` は関与しません。組み込みテンプレートから
> `package_manager: devbox` が削除されたあとも、カスタム Dockerfile で Nix / devbox を
> 自分でインストールして自前の entrypoint で `devbox.json` を処理することはできます。
> `playwright-docker/` はその例です。
>
> ただし `aw build` の snapshot は別です。`aw build` はカスタム Dockerfile のイメージ
> に対しても snapshot スクリプトを実行しますが、v5 のスクリプトは `devbox.json` を
> 扱いません。起動時のインストールは動きますが、`aw build` で焼き込むことは
> できません。詳細は [v4 → v5 移行ガイド](migration-v5.md)。

```
playwright-docker/
├── Dockerfile       ← dockerfile: で指定
├── entrypoint.sh    ← COPY entrypoint.sh で参照可能
└── mise.toml        ← コンテナ内で使うツール定義
```

### Dockerfile (`playwright-docker/Dockerfile`)

```dockerfile
FROM debian:bookworm-slim

RUN apt-get update && \
    apt-get install -y --no-install-recommends \
      git curl ca-certificates wget openssh-client sudo \
      # Playwright browser dependencies
      libglib2.0-0 libnspr4 libnss3 ... && \
    rm -rf /var/lib/apt/lists/*

RUN useradd -m -s /bin/bash agent && \
    echo 'ALL ALL=(ALL) NOPASSWD:ALL' >> /etc/sudoers

COPY entrypoint.sh /entrypoint.sh
RUN chmod +x /entrypoint.sh

WORKDIR /workspace
ENTRYPOINT ["/entrypoint.sh"]
CMD ["claude"]
```

### entrypoint.sh (`playwright-docker/entrypoint.sh`)

```bash
#!/bin/bash
set -e
. /aw-init.sh

# Playwright ブラウザのインストール等
if command -v npx > /dev/null 2>&1; then
  npx -y playwright install chromium
fi

aw_exec "$@"
```

## リファレンス用コマンド

```bash
# デフォルトの aw-init.sh を確認
aw default-init-script

# デフォルトの Dockerfile を確認
aw default-dockerfile
```

## プロファイル設定の適用

次の設定は、カスタム Dockerfile を使うプロファイルでもそのまま効きます。aw は Dockerfile をビルドしたあと、そのイメージを `FROM` にした小さなレイヤーを自動で生成してビルドし、そこで設定を適用します。

| 設定 | 重ねるレイヤーでの処理 |
|---|---|
| `ca_cert` | `update-ca-certificates`（Debian 系）または `update-ca-trust`（RHEL 系）で登録 |
| `packages` / `packages.txt` | `apt-get` または `dnf` でインストール |
| `kubernetes.session_log` | pty-logger をインストール |

- どれも設定していない場合、レイヤーは重ねません。Dockerfile のイメージをそのまま使います
- 処理は root で行い、最後にベースイメージの `USER` に戻します
- ベースイメージには、使う設定に応じて `update-ca-certificates` / `update-ca-trust` と `apt-get` / `dnf` が必要です
- `build_env` は従来どおり `--build-arg` として Dockerfile に渡ります。Dockerfile に `ARG` を書けば受け取れます

> **Note:** 以前は `ca_cert` を設定すると、Dockerfile と同じディレクトリに `ca-cert.pem` が置かれるだけで、登録は Dockerfile 側で行う必要がありました。互換性のため `ca-cert.pem` は引き続き置かれますが、自分で `COPY` して登録する必要はなくなりました。

## `container_user` との連携

カスタム Dockerfile で `agent` 以外のユーザーを使う場合、`container_user` でそのユーザー名を aw に伝えてください。aw はこの値を使ってマウント先パス（`.gitconfig`、`.config/gh` など）やスナップショットの実行ユーザーを決定します。

```yaml
profiles:
  custom:
    environment: container
    launch: claude
    dockerfile: docker/Dockerfile.custom
    container_user: dev   # Dockerfile 内で useradd したユーザー名
```

`container_user` を指定しない場合、aw はデフォルトの `agent` ユーザーを前提とします。Dockerfile 内のユーザー名と一致しないと、マウント先や `aw build` の snapshot が正しく動作しません。

## 注意事項

- `os` と `dockerfile` は排他的です。`dockerfile` を指定すると `os` は無視されます
- `image` と `dockerfile` は共存可能です。`aw run` 時は `image` が優先され、`aw build` 時は `dockerfile` からビルドされます
- ビルドコンテキストは Dockerfile が置かれたディレクトリ全体です
- `COPY` で同じディレクトリ内のファイルを参照できます
- sudoers は `ALL ALL=(ALL) NOPASSWD:ALL` を推奨します。`aw` はコンテナをホストの UID で実行するため（`--user`）、ユーザー名ベースの sudoers ではイメージを異なる UID の環境で使い回す際に sudo が動作しません
