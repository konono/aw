# 設定リファレンス

`aw` が `.aw.yml` 形式の設定をどのように読み込み、マージし、バリデーションするかを説明します。

## 概要

`aw` は設定ファイルがなくても組み込みのスタータープロファイルで起動できます。設定ファイルがある場合は、組み込み設定とマージして、指定されたプロファイル名の有効なプロファイルを生成します。

## ファイルの場所

`aw` は以下の場所から設定を読み込みます:

1. バイナリに埋め込まれた組み込みスターター設定
2. `~/.config/aw/config.yml`
3. `<git ルート>/.aw.yml`

`git rev-parse --show-toplevel` が失敗した場合、カレントディレクトリの `.aw.yml` にフォールバックします。

`~/.config/aw/` にはプロファイル設定ファイルを配置します:

| ファイル | 用途 |
|---------|------|
| `config.yml` | プロファイル設定 |

`aw init` を実行すると、設定ファイルが `~/.config/aw/` に生成されます。パッケージやツールの定義はワークスペースの `packages.txt` や `mise.toml` で管理します。

## 解決と優先順位

優先順位は2つの軸で決まります:

1. **ソース優先順位**
   組み込みスターター設定 < グローバル設定 < プロジェクト設定
2. **同じファイル内**
   トップレベルの共有デフォルト < `profiles.<name>`

つまり、後に読まれたファイルが優先され、同じファイル内では `profiles.<name>` の明示的なフィールドがトップレベルの値より優先されます。

### 設定ポイント

設定は以下の場所から来ます:

- `internal/profile/embed/config.yml` に埋め込まれたスターター設定
- `~/.config/aw/config.yml`
- `.aw.yml`
- 上記いずれかのファイルのトップレベル共有デフォルト
- `profiles.<name>` のプロファイルごとのオーバーライド

### マージモデル

`aw` は設定を以下の手順で解決します:

1. 組み込みスターター設定を読み込む
2. `~/.config/aw/config.yml` があればオーバーレイ
3. `.aw.yml` があればオーバーレイ
4. 最終的なトップレベル共有デフォルトを全プロファイルに適用
5. 結果の有効なプロファイルをバリデーション

### フィールドごとのマージルール

- `env` はキーごとにマージ（後の値が優先）
- `env_file` は指定時に全体を置換
- `worktree` はフィールドごとにマージ
- `packages` は指定時に全体を置換（ワークスペースの `packages.txt` とマージされる）
- `mounts` は指定時に全体を置換
- `mount_gh` は明示的な三値動作:
  - 省略: 継承
  - `true`: 有効化
  - `false`: 無効化
- `mount_ssh` は `mount_gh` と同じ三値動作
- `ssh_agent_forwarding` は `mount_gh` と同じ三値動作
- `mount_container_sock` は `mount_gh` と同じ三値動作
- `mount_zellij` は `mount_gh` と同じ三値動作
- `share_claude_projects` は `mount_gh` と同じ三値動作（省略時のデフォルトは `true`）
- `gh_token` は `mount_gh` と同じ三値動作
- `mise_install` は `mount_gh` と同じ三値動作（`skip_mise_install` は非推奨、両方指定不可）
- `auto_deps_install` は `mount_gh` と同じ三値動作
- `os` と `dockerfile` は排他的。`image` と `dockerfile` は共存可能（`aw run` 時は `image` を使い、`aw build` 時は `dockerfile` でビルドする）

## YAML の構造

ネストした `defaults:` ブロックはありません。共有デフォルトはトップレベルにフラットに置きます:

```yaml
default: claude

environment: container
container_runtime: podman
mount_ssh: false

profiles:
  claude:
    launch: claude

  shell:
    launch: shell
```

`profiles.<name>` はトップレベルと同じフィールド名を使います。違いはセマンティクスです:

- トップレベルのフィールドは共有デフォルト
- `profiles.<name>` のフィールドはプロファイル固有のオーバーライド

## 最小限の例

```yaml
profiles:
  my-profile:
    environment: container
    launch: claude
```

## フルの例

```yaml
default: claude

environment: container
container_runtime: podman
mount_ssh: false
ssh_agent_forwarding: true
env:
  CLAUDE_CODE_USE_VERTEX: "1"

profiles:
  claude:
    launch: claude

  codex:
    launch: codex
    auth:
      on_launch:
        check: warn
      codex:
        login_mode: device
        credentials_store: file
        seed_from_host: if_missing

  opencode:
    launch: opencode

  host-shell:
    environment: host
    launch: shell

  worktree-claude:
    worktree: {}
    launch: claude

  ubi10-shell:
    launch: shell
    os: ubi10

  claude-vertex:
    launch: claude
    env:
      CLAUDE_CODE_USE_VERTEX: "1"
    mounts:
      - source: "~/.config/gcloud"
        target: "/home/agent/.config/gcloud"

  playwright:
    launch: claude
    dockerfile: playwright-docker/Dockerfile
    mounts:
      - source: "~/.config/gcloud"
        target: "/home/agent/.config/gcloud"
        mode: ro

  airgap:
    launch: claude
    image: 'aw-container:a1b2c3d4e5f6'
    mise_install: false
```

## トップレベルキー

### `default`

引数なしで `aw` を実行したときに使用するプロファイル名。省略した場合、`aw` は起動せずに利用可能なプロファイル一覧を表示します。

### 共有デフォルト

プロファイルのフィールドはトップレベルにも置けます。トップレベルのフィールドはマージ後の全プロファイルの共有デフォルトになります。

よく使われるトップレベルデフォルト:

- `environment`
- `container_runtime`
- `auth`
- `env`
- `env_file`
- `mount_gh`
- `mount_ssh`
- `ssh_agent_forwarding`
- `mount_container_sock`
- `mount_zellij`
- `share_claude_projects`
- `gh_token`
- `packages`
- `mounts`
- `os`
- `dockerfile`
- `container_user`
- `worktree`

### `profiles`

名前付きプロファイルの必須マップ。各キーがプロファイル名、各値が部分的または完全なプロファイル定義です。

## プロファイルフィールド

### `environment`（必須）

メインプロセスの実行場所を制御します。

- `host` — ホスト上で直接実行
- `container` — aw コンテナイメージ内で実行

### `launch`（必須）

`aw` が起動するものを制御します。

- `shell`
- `claude`
- `codex`
- `opencode`
- `cursor`
- `antigravity`

### `worktree`（任意）

指定した場合、`aw` は起動前に git worktree を作成します。

`worktree: {}` でデフォルト設定の worktree モードを有効化します。

サポートされるフィールド:

- `base` — デフォルト `origin/main`
- `dir` — worktree を作成するディレクトリ
- `on-create` — worktree 作成後に実行するシェルコマンド
- `on-end` — 起動プロセス終了後に実行するシェルコマンド

フックで利用可能な環境変数:

- `AW_WORKTREE_PATH`
- `AW_WORKTREE_BRANCH`
- `AW_REPO_ROOT`
- `AW_PROFILE_NAME`
- `AW_ENVIRONMENT`

### `reaper`（任意）

コンテナ終了後の後処理（reaper）の動作を制御します。`environment: container` の場合のみ有効です。

サポートされるフィールド:

- `timeout` — reaper のタスク実行タイムアウト（秒）。デフォルト `60`、最大 `3600`
- `keep-container` — `true` の場合、コンテナ終了後も削除せず保持（デバッグ用）。デフォルト `false`
- `report-retention` — 保持するレポート件数。デフォルト `10`、最大 `100`
- `collect-logs` — コンテナ終了時に診断情報（`logs`、`inspect` の出力など）を `~/.config/aw/reaper/dumps/` に保存するか。`on_failure`（デフォルト。終了コードが 0 以外のとき）/ `always` / `never`。Unix では保存先のディレクトリとファイルを本人だけがアクセスできる権限（0700 / 0600）で作ります（Windows では ACL を設定しないため、この保証はありません）。`inspect` の出力のうち環境変数の値（`Config.Env`、`KEY=<redacted>`）と起動コマンドの記録（`Config.CreateCommand`）は伏せ字にして保存します。伏せ字になるのはこの 2 つだけで、コマンド引数（`Args` など）やラベルといったほかのフィールドは、秘密が含まれていればそのまま残ります。`logs` にもコンテナ内のツールが出力した内容がそのまま入ります。過去のダンプの内容を遡って伏せ字にはしません。Unix では、reaper が collectDump を実行する際に既存ダンプの権限も補正します（補正失敗はログに記録します）

```yaml
profiles:
  debug-claude:
    environment: container
    launch: claude
    reaper:
      timeout: 120
      keep-container: true
      report-retention: 20
```

### `auth`（任意）

プロファイルに対する `aw auth ...` の動作と、起動時の認証状態チェック（任意）を制御します。

通常は `aw auth login claude|codex|opencode|cursor|antigravity` がメインのエントリポイントです。このコマンドはコンテナ（OS 未指定時は Debian 13）で実行するため、ホストにツールがインストールされていなくても動作します。`defaults` のイメージ関連設定（`os`、`image`、`dockerfile`、`image_pull_policy`、`container_runtime`、`container_user`、`ca_cert`、`build_env`）は引き継ぎます。`packages`、`env`、`mounts` などは引き継がず、信頼されていないプロジェクトの `image` / `dockerfile` も適用しません。

Codex の場合、`aw auth login codex` はデフォルトで `codex login --device-auth` を実行します。コンテナや Podman machine 内ではブラウザコールバックが不安定なためです。明示的に localhost コールバックフローを使いたい場合のみ `auth.codex.login_mode: browser` を設定してください。

特定プロファイルの `env`、`mounts`、runtime 設定で認証を実行する必要がある場合のみ `aw auth ... --profile <name>` を使用してください。

`auth` はトークンや API key を保存しません。それらは各 CLI 独自の認証ストアまたは外部クラウド認証情報に保存されます。

`env`、`mounts`、プロバイダー固有の認証情報による外部認証を使うプロファイルでは、`auth` を完全に省略してください。

例:

```yaml
profiles:
  codex:
    environment: container
    launch: codex
    auth:
      on_launch:
        check: warn
      codex:
        login_mode: device
        credentials_store: file
        seed_from_host: if_missing
        persist_auth: stage
        login_args:
          - --device-auth
```

サポートされるフィールド:

- `on_launch.check` — `none`、`warn`、または `require`
  - `none`: チェックをスキップ
  - `warn`: 認証がなさそうなら警告するが起動は続行
  - `require`: 認証がなさそうなら起動を停止
  - これは status check のみであり、自動ログインはしません
- `codex.login_mode` — `browser`、`device`、`api-key`、または `access-token`
- `codex.credentials_store` — `file`、`keyring`、または `auto`
- `codex.seed_from_host` — `if_missing`、`always`、または `never`
- `codex.persist_auth` — 現在は `stage` のみ
- `codex.login_args` — `codex login` に追加する引数
- `claude.login_mode` — `browser`、`console`、`email`、または `sso`
- `claude.login_args` — `claude auth login` に追加する引数
- `opencode.provider` / `opencode.method` — `opencode auth login` に渡すデフォルト値
- `opencode.login_args` — `opencode auth login` に追加する引数
- `antigravity.login_mode` — `no-browser`（デフォルト）または `browser`
- `antigravity.login_args` — `agy login` に追加する引数

### `env`（任意）

起動環境に渡す追加の環境変数。トップレベルとプロファイルごとの `env` はマージされます。

#### コンテナへの渡し方と制限

`environment: container` では、コンテナに渡す環境変数（`env`・`env_file`・aw が設定する変数）の値をコマンドライン引数に載せません。aw は値を一時ファイルに書いて `create --env-file` で渡し、`create` が終わった直後にファイルを削除してから `start` します。そのため、`ps` などで見えるコンテナ CLI の引数に値は出ません。

- 一時ファイルは、本人だけがアクセスできるディレクトリに作ります。Unix では権限 0700 のディレクトリと 0600 のファイルを作り、所有者と権限を確認します。Windows ではディレクトリの ACL を「現在のユーザーだけにフルコントロール」に置き換え、継承を切り、読み戻して確認します。これを確保できない場合は起動しません
- aw がクラッシュしたり強制終了（SIGKILL）されたりした場合は、削除処理が走らずファイルが残ることがあります。残ったファイルも本人だけが読める状態のままですが、削除までは保証しません
- `docker inspect` / `podman inspect` では、従来どおりコンテナの環境変数が見えます。コンテナランタイムを操作できる権限を持つ人は値を読めます

env-file は 1 行に 1 変数を `KEY=VALUE` のまま書く形式です（引用符やバックスラッシュは解釈されず、値の一部としてそのまま渡ります）。この形式で表せない値はコンテナを作る前にエラーで止まります。エラーには変数名と理由だけを表示し、値は表示しません。

- 改行（LF / CR）、NUL を含む値、UTF-8 として不正な値
- 空のキー、`=`・空白・改行・制御文字・Unicode の format 文字（BOM、ゼロ幅文字など）を含むキー、`#` で始まるキー、UTF-8 として不正なキー
- `KEY=VALUE` と改行を合わせて 60 KiB（61,440 バイト、UTF-8 換算）を超えるもの。Docker が env-file を読む際の 1 行 64 KiB の上限に余裕を持たせた値です

PEM 鍵のような複数行の秘密や大きな値は、ファイルにして read-only でマウントし（`mounts`）、ツールのファイル読み込み機能で読ませてください。`aw build --include` はファイルをイメージに焼き込むため、イメージを受け取った人に内容が渡ります。秘密の受け渡しには使わないでください。

### `env_file`（任意）

`KEY=VALUE` 形式のファイルから環境変数を読み込みます。`.env` と `.aw.yml` で同じ変数を二重管理しないために使います。文字列 1 つ、またはリストで指定できます。`environment: container` の場合のみ有効です。

```yaml
profiles:
  dev:
    environment: container
    launch: claude
    env_file: .env              # または [.env, .env.local]
    env:
      LOG_LEVEL: debug          # .env に LOG_LEVEL があっても、こちらが優先
```

- 相対パスは、そのフィールドを書いた設定ファイルのディレクトリ基準で解決されます（`.aw.yml` ならリポジトリルート、`~/.config/aw/config.yml` なら `~/.config/aw`）。`~/` はホームディレクトリに展開されます
- 複数ファイルを指定した場合、後のファイルの値が優先されます
- 同じキーが `env_file` と `env` の両方にある場合、**`env` の値が優先**されます
- 指定したファイルが存在しない場合はエラーになります
- ファイルはプロファイル選択時（`aw <profile>`、`aw auth --profile`、`aw manifest`）に読み込まれます
- 書式は `.aw-env` と同じです（`#` コメント・空行を無視、値の前後のダブルクォートを除去）
- プロジェクトの `.aw.yml` に書いた `env_file` は、`env` と同じく trust 確認の対象です
- `aw manifest` では、読み込んだ値も Deployment の `env` に平文で書き出されます
- `env_file` 由来の値は、子プロセス（`worktree-zellij` から起動される `aw claude` 等）へ引き継ぐ `.aw-profile-env` キャッシュには書き込まれません。子プロセスでも使いたい場合はトップレベルに `env_file` を書いてください

### `os`（任意）

組み込みのコンテナ OS テンプレート。有効な値:

- `debian12`
- `debian13`（省略時のデフォルト）
- `ubi9`
- `ubi10`
- `ubuntu2604`

`environment: container` の場合のみ有効。`dockerfile` と排他的です。

省略時のデフォルトは v7.2 で `debian12` から `debian13` に変わりました。Debian 12 を使い続けたい場合は `os: debian12` を明示してください。`aw build` で作った snapshot イメージは `image:` に書き戻されたイメージ名で起動するため、作り直すまで元の OS のままです。

### `image`（任意）

事前にビルド済みのコンテナイメージ名。`environment: container` の場合のみ有効。

`aw run` 時はこのイメージを直接使用します。イメージがローカルに存在しない場合はエラーになります。

`aw build` 時の動作は他のフィールドとの組み合わせで変わります:

- `image` + `dockerfile`: `dockerfile` でビルド（`image` は無視）
- `image` のみ + ワークスペースファイル（mise.toml 等）: `image` をベースに snapshot で増分ビルド（mise install → docker commit）
- `image` + `packages` / `packages.txt`: 通常起動では `image` を使い、起動時に不足する OS パッケージをインストール。`aw build` では `image` を無視してテンプレートからビルド
- `image` + `ca_cert` / `build_env`: `aw build` では `image` を無視してテンプレートからフルビルド
- `image` + `--no-cache`: `image` を無視してテンプレートからフルビルド（ビルド入力がある場合）

`aw build` でビルド結果を `image` に書き戻せます。

`image` に公式イメージのバージョン付きタグ（例: `ghcr.io/konono/aw-claude:6.0.1-debian12`）を書くと、aw を更新してもそのイメージのまま起動します。そのバージョンが aw 本体より古い場合は、起動時に警告が出ます。対象は起動するプロファイルの `image` だけで、`aw-build:...` などの独自イメージ、ほかのレジストリのイメージ、`latest` のようなバージョンなしのタグでは警告しません。aw のバージョンに合った公式イメージを使うには、`image` の行を消してください。

### `dockerfile`（任意）

カスタム Dockerfile のパス。git ルートからの相対パス（絶対パスも可）。`environment: container` の場合のみ有効。`os` と排他的です。`image` と併用可能（`aw run` は `image` を使い、`aw build` は `dockerfile` でビルド）。

`ca_cert`、`packages` / `packages.txt`、`kubernetes.session_log` はカスタム Dockerfile でも効きます。aw は Dockerfile をビルドしたあと、そのイメージの上にこれらを適用するレイヤーを自動で重ねます。Dockerfile 側に何か書く必要はありません。詳しくは [カスタム Dockerfile ガイド](custom-dockerfile.md#プロファイル設定の適用) を参照してください。

### `mise_install`（任意）

コンテナ起動時のプロジェクト mise.toml のインストール（および mise 未インストール時の curl フォールバック）を実行するかどうか。デフォルトは `true`（インストール実行）。`false` に設定するとスキップします。`environment: container` の場合のみ有効。

省略した場合、トップレベルのデフォルトから継承します。

> **非推奨**: `skip_mise_install` も引き続きサポートされますが、`mise_install` の使用を推奨します。両方を同時に指定するとエラーになります。

### `auto_deps_install`（任意）

コンテナ起動時にワークスペースの言語パッケージファイル（`requirements.txt`、`package.json`、`go.mod`、`Gemfile`、`Cargo.toml` 等）を検出し、依存関係を自動インストールするかどうか。`environment: container` の場合のみ有効。

対応ランタイムが mise.toml や PATH に存在しない場合、インストールはスキップされ警告ログが出力されます（ランタイムの自動インストールは行いません）。

毎起動インストールが走ります（`mise install` と同じパターン）。起動を高速化するには `aw build` でイメージに焼き込んでください。

省略した場合、トップレベルのデフォルトから継承します。

### `container_runtime`（任意）

使用するコンテナ CLI:

- `docker`
- `podman`

省略した場合、デフォルトは `docker` です。

### `container_user`（任意）

コンテナ内のユーザー名を指定します。ビルトイン OS テンプレート使用時は、このユーザー名で Dockerfile と entrypoint.sh がレンダリングされます。カスタム Dockerfile 使用時は、Dockerfile 内で作成したユーザー名と一致させてください。

**デフォルト: `"agent"`**

`container_user` を変更すると以下が連動して変わります:

- コンテナ内のホームディレクトリ（`/home/<container_user>`）
- マウント先のパス（`.gitconfig`、`.config/gh`、`.ssh-host`）
- ツール設定ディレクトリ（`.claude`、`.codex` など）
- スナップショットスクリプトの実行ユーザー

`environment: container` でのみ有効です。

### `packages`（任意）

コンテナイメージに追加でインストールする OS パッケージのリスト。`environment: container` の場合のみ有効。

```yaml
profiles:
  claude:
    environment: container
    launch: claude
    packages:
      - jq
      - tree
      - ripgrep
```

パッケージは 2 つの経路でインストールされます。`packages` や `packages.txt` だけを理由に、通常の `aw` 起動時にイメージをビルドすることはありません:

1. **通常起動時**（カスタム `dockerfile` 使用時を含む全モード）— `AW_PACKAGES` 環境変数としてコンテナに渡され、`aw-init.sh` が未インストールのものだけを `apt-get` または `dnf` でインストールします
2. **`aw build` 実行時**（`os` テンプレート使用時）— `AW_EXTRA_PACKAGES` ビルド引数として Dockerfile に渡され、イメージレイヤーに組み込まれます。イメージハッシュにも含まれるため、パッケージ構成が変わるとイメージが再ビルドされます。カスタム `dockerfile` 使用時は、Dockerfile のビルドのたびに aw が重ねるレイヤーへ組み込まれます

起動時はパッケージ一覧の指紋ではなく、Debian の `dpkg-query` または UBI の `rpm -q` で実際のインストール状態を確認します。`aw build` 済みのイメージなどで全パッケージが揃っていれば、`apt-get` / `dnf` は呼びません。`packages.txt` に追加した分だけが次の起動でインストールされます。

公式イメージからは毎回新しいコンテナを起動します。公式イメージに含まれないパッケージは起動のたびにネットワーク経由でインストールされるため、起動時間と通信量が増えます。重い構成やオフライン利用では `aw build` でパッケージをイメージに焼き込んでください。`apt-get update` / `apt-get install` / `dnf install` が失敗した場合、必要なパッケージが欠けたままツールを起動せずエラーで停止します。

パッケージ名は `[a-zA-Z0-9][a-zA-Z0-9.+_\-:]*` にマッチする必要があります。プロファイル YAML の不正な名前はバリデーションエラーになります。

#### ワークスペースパッケージファイル

ワークスペースルートに `packages.txt` を配置すると、プロファイルの `packages` とマージされます。`#` で始まる行はコメントとして無視され、不正な名前の行も無視されます。重複は自動的に除去されます。

パッケージ名はコンテナの OS に合わせて指定してください。Debian と UBI で名前が異なる場合は、OS ごとにプロファイルの `packages` を分けて指定できます。

```
# packages.txt（ワークスペースルート）
jq
tree
```

> **Note:** `~/.config/aw/packages.txt` によるグローバルパッケージ設定は廃止されました。ワークスペースの `packages.txt` またはプロファイルの `packages` フィールドを使用してください。

### `mount_gh`（任意）

ホストの `~/.config/gh` を読み取り専用でコンテナにマウントするかどうか。`gh` コマンド（PR 作成、Issue 管理など）をコンテナ内で使う場合に有効化します。

**デフォルト: `false`（無効）**。gh トークンは AI エージェントから読み取り可能であり、プロンプトインジェクション攻撃により外部に流出するリスクがあります。有効にする場合は、スコープを絞ったトークンの使用を推奨します。

省略した場合、トップレベルのデフォルトから継承します。組み込みスターター設定では `false` です。

### `gh_token`（任意）

ホストの `gh auth token` から GitHub トークンを取得し、コンテナに `GITHUB_TOKEN` 環境変数として渡します。コンテナ内で `gh` CLI や git HTTPS 操作（clone、push、fetch）が動作するようになります。

**デフォルト: `false`（無効）**。`mount_gh` と排他的です（両方を同時に指定するとバリデーションエラー）。

`environment: container` の場合のみ有効。

省略した場合、トップレベルのデフォルトから継承します。

### `mount_ssh`（任意）

ホストの `~/.ssh` を読み取り専用でコンテナにマウントするかどうか。コンテナのエントリポイントが鍵を `/dev/shm`（tmpfs）にコピーしてパーミッションを修正し、`/home/agent/.ssh` からそこへリンクします。フル SSH アクセス（サーバーログイン、鍵ベースの認証など）を提供します。

`/dev/shm` は tmpfs のマウントで、`docker commit` / `podman commit` に含まれないため、`aw save` で保存したイメージに秘密鍵は入りません。`/dev/shm` が書き込み可能な tmpfs としてマウントされていない場合や、空き容量が鍵のサイズに足りない場合は、鍵をコピーせずにエラーで起動を止めます（その場合は `ssh_agent_forwarding` を使ってください）。Docker / Podman のデフォルトの `/dev/shm` は 64MB で、通常の `~/.ssh` には十分です。

省略した場合、トップレベルのデフォルトから継承します。組み込みスターター設定では `false` です。

### `ssh_agent_forwarding`（任意）

ホストの SSH Agent をコンテナに転送し、Git SSH 操作（push、clone、fetch）を有効にするかどうか。`mount_ssh` と異なり、SSH 鍵ファイルはコンテナにコピーされません — SSH Agent ソケット（`SSH_AUTH_SOCK`）のみが転送されます。

ホスト側で SSH Agent が起動し、鍵が登録されている必要があります（`ssh-add -l` で確認）。

`mount_ssh: true` も設定されている場合、`ssh_agent_forwarding` は無視されます（`mount_ssh` が既にフル SSH アクセスを提供するため）。

省略した場合、トップレベルのデフォルトから継承します。組み込みスターター設定では `false` です。

**プラットフォームごとの動作:**
- Linux (Docker/Podman): `$SSH_AUTH_SOCK` を直接マウント
- macOS + Docker Desktop: Docker Desktop のファイル共有経由で動作
- macOS + Podman: `aw` が自動的に Podman VM への SSH トンネルを確立し、初回使用時に最小限の SELinux ポリシーモジュール（`aw_agent_sock`）をインストール。詳細は [コンテナ同期ガイド](container-sync.md) を参照

### `mount_container_sock`（任意）

コンテナランタイム（Docker/Podman）のソケットをコンテナにマウントし、docker-compose 等によるコンテナ操作を有効にするかどうか（DooD: Docker outside of Docker 方式）。

コンテナ内に `DOCKER_HOST` と `CONTAINER_HOST`（podman-remote 用）が `unix:///run/container.sock` に自動設定されます。docker-compose / docker CLI はユーザーが mise.toml やカスタム Dockerfile で別途インストールしてください。

**デフォルト: `false`（無効）**。

省略した場合、トップレベルのデフォルトから継承します。

**プラットフォームごとの動作:**
- Linux + Docker: `/var/run/docker.sock` を直接マウント
- macOS + Docker Desktop: Docker Desktop のファイル共有経由で動作
- Linux + Podman: `podman info` でソケットパスを自動検出（rootless 対応）
- macOS + Podman: Podman VM 内の `/run/podman/podman.sock` をマウント

**⚠ セキュリティ:** AI エージェントがホスト（または Podman VM）のコンテナランタイムにフルアクセスできるようになります。有効化時に Warning ログが出力されます。

### `mount_zellij`（任意）

ホストの zellij セッションソケットをコンテナに転送し、コンテナ内から `zellij action` コマンド（`send-keys`、`list-panes` 等）でホスト側のペインを操作できるようにします。

aw をゼリジセッション内で起動する必要があります（`ZELLIJ_SESSION_NAME` 環境変数が設定されている状態）。

**デフォルト: `false`（無効）**。

省略した場合、トップレベルのデフォルトから継承します。

**動作の仕組み:**

aw はホスト側で TCP リレー（zellij Unix ソケットへの中継）を起動し、コンテナ内では `aw-sockrelay` バイナリが zellij が期待するパスに Unix ソケットを作成して TCP リレーに接続します。zellij バイナリ（v0.44.3）もコンテナにインストールされます。

```
コンテナ: zellij CLI → Unix socket → aw-sockrelay → TCP → aw (ホスト) → zellij socket
```

**ビルド要件:** ホストに Go ツールチェインが必要です（`aw-sockrelay` のクロスコンパイルに使用）。

**⚠ セキュリティ:** コンテナ内のプロセスがホストの zellij セッションを操作できるようになります（ペイン作成・キー送信・レイアウト変更等）。有効化時に Warning ログが出力されます。

### `share_claude_projects`（任意）

Claude Code のセッション履歴（transcript）をホストと共有します。ホストの `~/.claude/projects/<プロジェクト>/`（`CLAUDE_CONFIG_DIR` が設定されていればその下の `projects/`）を、コンテナの `/home/agent/.claude/projects/<プロジェクト>/` に書き込み可能でマウントします。`<プロジェクト>` は Claude Code と同じ規則（作業ディレクトリの英数字以外を `-` に置き換えたもの）で決まります。

これにより、コンテナで作ったセッションをホストの `claude -r` や [claude-recall](https://github.com/babarot/claude-recall) から再開でき、コンテナ内の `/resume` でもホストのセッションを再開できます。

**デフォルト: `true`（有効）**。Claude Code を起動するコンテナプロファイルでのみ使われます。

省略した場合、トップレベルのデフォルトから継承します。

- マウントするのは**現在のプロジェクトのディレクトリだけ**です。コンテナの `projects/` には空のディレクトリ（`~/.agent-workspace/claude-projects-shadow/<プロジェクト>/`）を重ねてマウントし、その上に現在のプロジェクトを重ねます。このため、ホストの他プロジェクトの transcript も、以前のバージョンが `~/.agent-workspace/claude/projects/` に残した他プロジェクトの transcript も、コンテナからは見えません
- コンテナ内で別のフォルダから Claude Code を起動した場合、その transcript は `~/.agent-workspace/claude-projects-shadow/<プロジェクト>/` に保存されます。ここは現在のプロジェクト専用で、他のプロジェクトのコンテナやホストとは共有しません
- worktree を使うプロファイルでは、worktree のパスに対応するディレクトリをマウントします
- 以前のバージョンで `~/.agent-workspace/claude/projects/<プロジェクト>/` に保存された transcript（`<プロジェクト>` はコンテナから見えたパスで決まります。Windows では `/c/...` 形式）は、そのプロジェクトで初めて起動したときにホスト側へコピーされます。同名のファイルは上書きせず、更新日時も保持します。コピー済みの印として元のディレクトリに `.aw-migrated-to-host` を置き、2回目以降はコピーしません（ホストで削除した transcript が復活しないように）。元のファイルは削除しません
- コンテナ内の Claude Code も、ホストと同じく古い transcript を自動削除します（`cleanupPeriodDays`、既定 30 日）
- プロジェクトのパスが長すぎて（ディレクトリ名が 200 文字超）Claude Code が別の命名規則を使う場合は共有せず、警告を出して従来どおりステージングディレクトリに保存します

`false` にすると共有せず、transcript は従来どおり `~/.agent-workspace/claude/projects/` に保存されます。

**⚠ セキュリティ:** コンテナ内のプロセスが、現在のプロジェクトのセッション履歴を読み書きできます。ホストで再開するセッションの内容がコンテナから改変される可能性があるため、信頼できないコードを扱うプロファイルでは `false` を検討してください。プロジェクト設定（`.aw.yml` 等）で `share_claude_projects: true` を指定した場合は、信頼確認の対象になります。

### `mounts`（任意）

コンテナプロファイル用の追加バインドマウント。

各マウントでサポートされるフィールド:

- `source` — ホストパス（`~` 展開に対応）
- `target` — コンテナパス
- `mode` — `ro`（デフォルト）または `rw`
- `options` — Docker/Podman のマウントオプション（例: `"z"`, `"Z,nocopy"`, `"cached"`）

### `build`（任意）

`aw build` コマンド用の設定。`environment: container` の場合のみ有効。

> **Note:** 旧 `export:` フィールドも後方互換のため読み込まれますが、`build:` の使用を推奨します。

サポートされるフィールド:

- `include` — ホストのディレクトリをイメージ内にコピーするリスト。各エントリは `src`（ホストパス）と `dst`（コンテナ内の絶対パス）を持つ
- `env` — イメージに焼き込む環境変数のマップ

```yaml
profiles:
  airgap:
    environment: container
    launch: claude
    build:
      include:
        - src: ./certs
          dst: /usr/local/share/ca-certificates
      env:
        HTTP_PROXY: http://proxy.corp:8080
```

CLI フラグ（`--include`, `--env`）でも指定でき、設定ファイルの値とマージされます。

### `build_env`（任意）

`docker build` / `podman build` に `--build-arg` として渡されるキー・バリューのマップ。ビルド時のみ有効で、イメージの `ENV` には焼き込まれません。`environment: container` の場合のみ有効。

```yaml
profiles:
  claude:
    environment: container
    launch: claude
    build_env:
      HTTP_PROXY: "http://proxy.corp:8080"
      HTTPS_PROXY: "http://proxy.corp:8080"
```

CLI フラグ `--build-arg KEY=VAL` でも指定でき、設定ファイルの値とマージされます（同一キーは CLI が優先）。

```bash
aw build claude --build-arg GITHUB_TOKEN=$GITHUB_TOKEN
```

> **Note:** `build_env` および `--build-arg` のキーに `AW_` プレフィックスは使用できません（内部ビルド引数と衝突するため）。

### `ca_cert`（任意）

イメージに登録する CA 証明書（PEM）のパス。社内プロキシなどで TLS を検査する環境向けです。`~` はホームディレクトリに展開され、相対パスは aw を実行したディレクトリからの相対になります（絶対パスか `~` の利用を推奨）。`environment: container` の場合のみ有効。トップレベルに書くと全プロファイルの既定値になります。

```yaml
ca_cert: ~/certs/corp-ca.pem      # 全プロファイル共通

profiles:
  claude:
    environment: container
    launch: claude
    ca_cert: ~/certs/team-ca.pem  # プロファイル単位で上書き
```

どこで登録されるかはイメージの決まり方によって変わります:

- `image` も `dockerfile` も無い場合: 公式イメージは使わず組み込みテンプレートからビルドし、AI ツールのインストール前に `update-ca-certificates`（Debian / Ubuntu）または `update-ca-trust`（UBI）で登録します。証明書の内容はイメージのハッシュに含まれるため、ファイルを差し替えると次回起動時に再ビルドされます。
- `image` が無く `dockerfile` がある場合: Dockerfile をビルドしたあと、その上に重ねるレイヤーで登録します（[`dockerfile`](#dockerfile任意) 参照）。Dockerfile 自身のビルド中（ベースでのツールのインストールなど）に CA が必要なら、Dockerfile 側で設定してください。
- `image` がある場合（通常起動）: `dockerfile` があってもそのイメージがそのまま使われ、`ca_cert` によるビルドは行われません。CA が必要ならイメージ自体に含めてください。`aw build` では `image` を無視してビルドするため、上の 2 つのどちらかになります。

### `image_pull_policy`（任意）

公式イメージの取得方法。`auto`（デフォルト）/ `always` / `never` / `build`。`environment: container` の場合のみ有効です。各値の動作は[プレビルドイメージ](images.md#image_pull_policy)を参照してください。

## 組み込みスターター設定

設定ファイルがない場合、`aw` は組み込みスターター設定が読み込まれたかのように動作します。スターター設定は現在以下を提供します:

- `claude`
- `shell`
- `codex`
- `opencode`
- `cursor`
- `antigravity`
- `debian12-shell`
- `ubi9-shell`
- `ubi10-shell`
- `ubuntu2604-shell`

組み込みのデフォルトプロファイルは `claude` です。

現在のスターター設定を `~/.config/aw/config.yml` に書き出すには:

```bash
aw init
```

## バリデーションルール

`aw` は実行のたびに有効なプロファイルをバリデーションします。

現在のルール:

1. 少なくとも1つのプロファイルが存在すること
2. `default` が設定されている場合、既存のプロファイルを指していること
3. `environment` は必須で `host` または `container` であること
4. `launch` は必須で `shell`、`claude`、`codex`、`opencode`、`cursor`、`antigravity` のいずれかであること
5. `os` はサポートされている組み込みテンプレートのいずれかであること
6. `os` は `environment: container` の場合のみ有効
7. `dockerfile` は `environment: container` の場合のみ有効
8. `image` は `environment: container` の場合のみ有効
9. `os` と `dockerfile` は排他的。`image` と `dockerfile` は共存可能
10. `container_runtime` は `docker` または `podman` であること
11. `mise_install` / `skip_mise_install` は `environment: container` の場合のみ有効（両方同時指定不可）
12. `auto_deps_install` は `environment: container` の場合のみ有効
13. `mounts` は `environment: container` の場合のみ有効
14. すべてのマウントに `source` と `target` の両方が必要
15. `container_user` は `environment: container` の場合のみ有効
16. `ssh_agent_forwarding` は `environment: container` の場合のみ有効
17. `gh_token` は `environment: container` の場合のみ有効
18. `mount_gh` と `gh_token` は排他的
19. `mount_container_sock` は `environment: container` の場合のみ有効
20. `mount_zellij` は `environment: container` の場合のみ有効
21. `auth.on_launch.check` が設定されている場合、`none`、`warn`、`require` のいずれかであること
22. `auth.codex.login_mode` が設定されている場合、`browser`、`device`、`api-key`、`access-token` のいずれかであること
23. `auth.codex.credentials_store` が設定されている場合、`file`、`keyring`、`auto` のいずれかであること
24. `auth.codex.seed_from_host` が設定されている場合、`if_missing`、`always`、`never` のいずれかであること
25. `auth.codex.persist_auth` が設定されている場合、現在は `stage` であること
26. `auth.claude.login_mode` が設定されている場合、`browser`、`console`、`email`、`sso` のいずれかであること
27. `auth.antigravity.login_mode` が設定されている場合、`no-browser`、`browser` のいずれかであること
27. `reaper` は `environment: container` の場合のみ有効
28. `reaper.timeout` は 0〜3600 の範囲であること
29. `reaper.report-retention` は 0〜100 の範囲であること
30. `packages` は `environment: container` の場合のみ有効
31. `packages` の各パッケージ名は `[a-zA-Z0-9][a-zA-Z0-9.+_\-:]*` にマッチすること

## コンテナに同期されるホスト設定

`environment: container` を使用する場合、`aw` は以下のホスト設定を自動的に処理します:

- `~/.gitconfig` → `/home/agent/.gitconfig`
- `~/.config/gh` → `/home/agent/.config/gh`（`mount_gh: true` の場合のみ。デフォルト無効）
- `~/.claude/settings.json` → `/home/agent/.claude/settings.json`
- `~/.claude/CLAUDE.md` → `/home/agent/.claude/CLAUDE.md`
- `~/.claude/hooks` → `/home/agent/.claude/hooks`
- `~/.claude/plugins` → `/home/agent/.claude/plugins`
- `~/.claude/commands` → `/home/agent/.claude/commands`
- `~/.claude/agents` → `/home/agent/.claude/agents`

`~/.ssh` はデフォルトではマウントされません。フル SSH アクセスには `mount_ssh: true`、Git 操作のみなら `ssh_agent_forwarding: true` を設定してください。

## Kubernetes マニフェスト生成

`aw manifest` コマンドでプロファイルから K8s マニフェストを生成できます。ローカル Docker/Podman のフローには影響しません。

### kubernetes: セクション

プロファイルに `kubernetes:` を追加すると、`aw manifest` の生成内容をカスタマイズできます:

```yaml
profiles:
  k8s-claude:
    launch: claude
    environment: container
    gh_token: true
    kubernetes:
      mode: chat                    # "interactive" (default) / "chat"
      namespace: dev-agents         # default: "aw"
      registry: ghcr.io/myorg       # aw build --push 時のレジストリ
      resources:
        requests: { cpu: "1", memory: 2Gi }
        limits:   { cpu: "4", memory: 8Gi }
      node_selector:
        kubernetes.io/arch: amd64
      tolerations:
        - key: dedicated
          value: ai-agent
          effect: NoSchedule
      service_account: my-sa        # 既存 SA を使う場合（SA リソース生成をスキップ）
      image_pull_secrets: [ghcr-secret]
      pod_labels: { team: backend }
      pod_annotations: {}
      workspace_size: 10Gi          # 指定時のみ PVC 生成
      storage_class: gp3
      secrets:                      # 認証情報の注入
        env:
          - ANTHROPIC_API_KEY
          - CLAUDE_CODE_USE_VERTEX
        files:
          - source: ~/.config/gcloud/application_default_credentials.json
            mountPath: /home/agent/.config/gcloud/application_default_credentials.json
            env: GOOGLE_APPLICATION_CREDENTIALS
```

### イメージの選び方

`aw manifest` が使うイメージは、`--image` → プロファイルの `image` → 公式イメージの順に決まります。`kubernetes.registry` を指定すると、公式イメージのレジストリ部分だけを置き換えます。

`dockerfile`、`ca_cert`、`container_user`（`agent` 以外）、`build_env`、`kubernetes.session_log` は、ローカル起動ではローカルでビルドしたイメージに焼き込まれる設定です。クラスタはそのイメージを pull できず、公式イメージにはこれらの設定が入っていません。プロファイルの `packages` も同様です。ローカル起動では起動時にインストールしますが、生成される Deployment にはその処理がありません（ワークスペースの `packages.txt` は `aw manifest` では読み込みません）。そのため、これらを設定したプロファイルで `image` も `--image` も無い場合、`aw manifest` はエラーで止まります。先に `aw build <profile> --push --registry <registry>` でイメージを push し、`image:` に設定するか `--image` で指定してください。

### 利用モード

| モード | 用途 | Pod の動作 |
|---|---|---|
| `interactive` | 開発者が `kubectl attach` で接続 | ツールコマンドを直接起動 (stdin/tty あり) |
| `chat` | Slack Bot が `kubectl exec` でプロンプト送信 | `sleep infinity` で待機、exec で実行 |

### secrets 設定

`kubernetes.secrets` を省略すると、ホスト環境から既知の認証情報 (Vertex AI, Bedrock, GCP ADC, `OPENAI_API_KEY`, `CURSOR_API_KEY`, Codex の `~/.codex/auth.json` 等。`antigravity` プロファイルでは `GEMINI_API_KEY`, `GOOGLE_GEMINI_BASE_URL`, `AGY_ADC_AUTH` と GCP ADC のみ) を自動検出します。明示的に指定した場合は自動検出は無効になります。Cursor や Antigravity の OAuth トークン（OS キーリング等）は自動検出しません。

- `secrets.env` — ホストの環境変数を K8s Secret (envFrom) に転送
- `secrets.files` — ホストのファイルを K8s Secret に埋め込み、Pod 内にマウント。`env` フィールドでマウントパスを環境変数として設定可能

### コマンド例

```bash
# マニフェスト生成 (stdout)
aw manifest k8s-claude --name alice

# ファイルに出力
aw manifest k8s-claude --name alice -o ./manifests/

# イメージビルド + push
aw build k8s-claude --push --registry ghcr.io/myorg

# クラスタに適用
aw manifest k8s-claude --name alice | kubectl apply -f -
```

## Tips

- `aw profiles` で利用可能なプロファイルとその読み込み元を確認できます
- `aw init` はカスタマイズしたい場合のみ実行してください
- プロファイル名は短く、わかりやすくしましょう
- チームで共有する場合は `.aw.yml` をコミットしてください
