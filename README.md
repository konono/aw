# aw

AI エージェントを止めずに走らせるための、使い捨ての Linux ワークスペース。

![demo](demo.gif)

```bash
cd your-project
aw
```

これだけで、カレントディレクトリをマウントした Debian コンテナの中で Claude Code が立ち上がります。確認ダイアログは出ません。エージェントはコンテナの中で好きにパッケージを入れ、コマンドを叩き、作業を進めます。開発ツールやパッケージがホストにインストールされることはありません。

## 背景

エージェントにまとまった仕事を任せて、自分は別のことをする。auto mode や `bypassPermissions` が普通に使われるようになって、そういう働き方はもう特別なものではなくなりました。

困るのは、エージェントを放っておくほど手元のマシンが荒れていくことです。グローバルに入った npm パッケージ、いつの間にか増えた Python のバージョン、どこかの dotfile への追記。悪意がなくてもこうなりますし、読み込んだ Web ページにプロンプトインジェクションが仕込まれていれば、ホストの SSH 鍵や環境変数まで手が届いてしまいます。かといって 1 コマンドずつ承認していたら、任せる意味がありません。

aw はこの間を取ります。エージェントには全権限を渡し、そのかわりホスト側で触れられる範囲を、プロジェクトディレクトリと、aw が管理する領域、それに自分で明示的にマウントしたものに絞ります。

## aw でできること

### 1. エージェントを止めずに動かし、ホストは汚さない

コンテナから見えるホスト側のものは、基本的にプロジェクトディレクトリ（読み書き可）と `.gitconfig`（読み取り専用）です。ほかには aw が管理する `~/.agent-workspace/<tool>/`（認証情報や設定）と、Claude Code の場合は現在のプロジェクトの transcript がマウントされます（[何が残り、何が消えるか](#何が残り何が消えるか)）。Claude Code は `--permission-mode bypassPermissions`、Codex は `-a never` で起動するので、途中で承認を求めて止まることはありません。

エージェントが `sudo apt install` しても `curl | sh` しても、影響はそのコンテナの中で終わります。コンテナは終了後に自動で削除されます。SSH agent や GitHub トークン、Docker ソケットを渡したい場合は、必要なものだけ明示的にオンにします（[利便性とリスクのバランス](#利便性とリスクのバランス)）。

`worktree: {}` を付ければ、起動のたびに新しい git worktree が切られます。ターミナルを 3 つ開けば 3 つのエージェントが別々のブランチと別々のコンテナで並行して作業し、気に入らなかったものは worktree ごと捨てられます。

### 2. コンテナで作った環境を、そのままホストでも使える

使い捨てといっても、成果まで捨てるわけではありません。

- **ツールの構成は `mise.toml` に残る。** コンテナ内のランタイムは [mise](https://mise.jdx.dev/) で管理します。エージェントが `mise use node@22` すれば、その結果はプロジェクトの `mise.toml` と `mise.lock` に書かれます。ホストで `mise install` すれば同じバージョンが入ります。
- **コードと worktree はホストにある。** プロジェクトは bind mount なので、コンテナを抜けた瞬間からホストのエディタで続きを書けます。コンテナ内で作ったファイルもホストのユーザー所有になります。
- **会話の履歴もホストと共有する。** Claude Code の transcript はホストの `~/.claude/projects/` に保存されます。コンテナで始めたセッションをホストの `claude -r` で再開することも、その逆もできます。
- **環境ごと持ち出せる。** 固まった環境は `aw build` でイメージに焼き込み、`--save` で tar に、`--push` でレジストリに出せます。`aw manifest` を使えば同じ構成を Kubernetes に載せることもできます。

### 3. まだ形になっていないものを、気兼ねなく試す

新しいフレームワークを触ってみたい、聞いたことのないツールを入れてみたい、依存関係がどう絡むのかまだ分からない。こういう段階のものほど、ホストに入れるのはためらわれます。

aw なら、とりあえずコンテナで試して、だめなら抜けるだけです。試行錯誤の進め方に合わせて、固め方も段階的に選べます。

| 段階 | やること | 残り方 |
|------|---------|--------|
| 試す | コンテナ内で `sudo apt install` や `mise use` | 抜けたら消える（`mise use` の結果は `mise.toml` に残る） |
| 宣言する | `mise.toml` と `packages.txt` に書く | 起動のたびに自動でインストールされる |
| 固める | `aw build` で焼き込む | 起動時のインストールが不要になる |
| 手作業ごと保存する | `aw save` でコンテナを commit | 次回からそのイメージで起動する |

ツールもパッケージもホストには入っていないので、試したことの後片付けは要りません。

### 4. macOS や Windows から、すぐ Linux で動かす

Linux 向けの手順書を Mac で試したい、本番が RHEL 系なので UBI で動作を確かめたい。そういうときに VM を立てる必要はありません。

```bash
aw shell              # Debian 13
aw debian12-shell     # Debian 12
aw ubi9-shell         # UBI 9
aw ubi10-shell        # UBI 10
aw ubuntu2604-shell   # Ubuntu 26.04
```

公式のプレビルドイメージを GHCR で配布しているので、初回もローカルでのビルドを待たずに pull だけで始められます。amd64 と arm64 の両方があり、Apple Silicon でもネイティブに動きます。ホストは Linux、macOS、Windows（Docker Desktop または Podman Desktop + WSL2）に対応しています。

## はじめる

### 必要なもの

| ツール | 必須 | 用途 |
|--------|:----:|------|
| [Podman](https://podman.io/docs/installation) または [Docker](https://docs.docker.com/get-docker/) | ✓ | コンテナの実行（デフォルトは Podman） |
| `git` | | `worktree` 機能を使う場合 |

### インストール

[GitHub Releases](https://github.com/konono/aw/releases/latest) から OS と CPU に合ったバイナリを取ってきて、PATH の通った場所に置きます。Linux / macOS / Windows それぞれに amd64 と arm64 があります。

```bash
# macOS (Apple Silicon) の例。linux_amd64、darwin_amd64 なども同じ形
mkdir -p "$HOME/.local/bin"
curl -fsSL https://github.com/konono/aw/releases/latest/download/aw_darwin_arm64.tar.gz | tar xz -C "$HOME/.local/bin" aw
```

`~/.local/bin` が PATH に入っていなければ、シェルの設定に `export PATH="$HOME/.local/bin:$PATH"` を足してください。

Windows は `aw_windows_amd64.zip` / `aw_windows_arm64.zip` を展開してください。入れたあとの更新は `aw update` でできます。

### 初回起動

```bash
aw login claude   # コンテナ内で使う認証を済ませる（初回のみ）
aw                # claude プロファイルで起動
```

ホストで Claude Code にログインしていても、コンテナ側の認証は別です。認証情報は `~/.agent-workspace/<tool>/` に保存されるので、一度ログインすればコンテナを作り直しても維持されます（[認証ガイド](docs/authentication.md)）。

設定ファイルがなくてもそのまま動きます。カスタマイズしたくなったら `aw init` で `~/.config/aw/config.yml` に雛形を書き出せます。Docker を使う場合は `container_runtime: docker` を設定してください（自動検出はしません）。

### Linux で Podman を使う場合

ルートレス Podman は systemd のユーザーセッションを必要とします。SSH ログインなどでセッションが作られない環境ではビルドが `Permission denied` で失敗するので、先に次を実行しておいてください。

```bash
sudo loginctl enable-linger $(whoami)
```

なお、ルートレス Podman での初回起動はレイヤーの ID-mapped copy のため数分かかることがあります。2 回目からは速くなります。途中で Ctrl+C すると最初からやり直しになるので、初回は待ってください。

### シェル補完

```bash
eval "$(aw completion zsh -c)"    # zsh
eval "$(aw completion bash -c)"   # bash
aw completion fish -c | source    # fish

aw completion zsh                 # .zshrc に書く内容を表示
```

サブコマンドとフラグに加えて、プロファイル名やツール名も補完されます。

## 仕組み

```
┌─ ホスト ──────────────────────────────────────────────────────┐
│                                                               │
│  ┌─ コンテナ（使い捨て）───────────────────────────────────┐  │
│  │                                                         │  │
│  │  AI エージェント（承認なしで実行）                      │  │
│  │  Claude Code / Codex / OpenCode / Cursor / Antigravity  │  │
│  │                                                         │  │
│  │  ├── プロジェクト  ← bind mount (RW)                    │  │
│  │  ├── .gitconfig    ← bind mount (RO)                    │  │
│  │  ├── 認証・設定     ← ~/.agent-workspace/<tool> (RW)    │  │
│  │  ├── transcript    ← ~/.claude/projects/<PJ> (RW)       │  │
│  │  └── mise（コンテナ内で完結）                           │  │
│  │                                                         │  │
│  │  ─── オプトインで追加 ────────────────────────────      │  │
│  │  ├── SSH Agent socket   (ssh_agent_forwarding)          │  │
│  │  ├── GitHub トークン    (gh_token)                      │  │
│  │  ├── Container socket   (mount_container_sock)          │  │
│  │  └── カスタムマウント    (mounts, デフォルト RO)        │  │
│  └─────────────────────────────────────────────────────────┘  │
│                                                               │
│  ✕ ホストのファイルシステム（マウントされていない部分）       │
│  ✕ ホストの環境変数・プロセス                                 │
│  ✕ ホストの SSH 鍵（agent forwarding なら鍵自体は渡らない）   │
└───────────────────────────────────────────────────────────────┘
```

隔離しているのはファイルシステムで、ネットワークは制限していません。エージェントは普通に Web を調べたりパッケージを取ってきたりできます。

### 何が残り、何が消えるか

| データ | 残る | 保存先 |
|--------|:----:|--------|
| プロジェクトのコード変更 | ✓ | ホスト（bind mount） |
| git worktree | ✓ | ホスト（`git worktree remove` するまで残る） |
| `mise.toml` / `mise.lock` | ✓ | ホスト（プロジェクト内） |
| セッション履歴 | ✓ | Claude Code はホストの `~/.claude/projects/<プロジェクト>/`、他のツールは `~/.agent-workspace/<tool>/` |
| 認証トークン、ツール設定、プラグイン | ✓ | `~/.agent-workspace/<tool>/` |
| mise で入れたツールの実体 | ✗ | 起動時に再インストール（`aw build` で焼き込める） |
| コンテナ内で `sudo apt install` したもの | ✗ | 消える（`packages.txt` に書くか `aw save`） |
| その他コンテナ内の一時ファイル | ✗ | 消える |

### ホストの設定の引き継ぎ

ホストの `~/.claude/` はそのままマウントしません。`settings.json`、`CLAUDE.md`、`hooks/`、`commands/`、`plugins/` などをステージングディレクトリ `~/.agent-workspace/claude/` にコピーし、それをコンテナに渡します。同期はホストからコンテナへの一方向なので、エージェントがコンテナ内で設定を書き換えても、次の起動でホストの内容に戻ります。

transcript だけは例外で、現在のプロジェクトの `~/.claude/projects/<プロジェクト>/` を書き込み可能でマウントしています。他のプロジェクトの履歴はコンテナからは見えません。共有したくなければ `share_claude_projects: false` を設定してください。詳しくは[コンテナ同期ガイド](docs/container-sync.md)にあります。

### ファイルの所有者

イメージは UID 1001 / GID 0 で作り、全ディレクトリに `chmod g=u` をかけています。実行時はホストの UID/GID に root グループを補助グループとして足して起動します（OpenShift でおなじみの GID 0 パターン）。このため、どの UID でもイメージを作り直さずに動き、コンテナ内で作ったファイルはホストでも自分の所有になります。root（UID 0）での実行は、Claude Code が root での起動を拒否するためサポートしていません。

### 後片付け

コンテナは detached で起動し、aw はそこに attach しているだけです。ターミナルを閉じてもコンテナは生き残り、終了を待ってから reaper というバックグラウンドプロセスが SSH トンネルやソケット、コンテナ本体を片付けます。片付けに失敗したときは `aw reaper recover` でやり直せます。`aw doctor` を実行すると、ランタイム、認証、プロファイル、reaper の状態をまとめて確認できます。

```bash
aw reaper show              # 最新レポートの詳細
aw reaper list              # レポート一覧
aw reaper recover <name>    # 失敗したタスクを再実行
```

## 利便性とリスクのバランス

ここに挙げる連携は、どれもデフォルトではオフです。便利さが欲しくなったら、必要な分だけオンにしてください。

| オプション | できるようになること | リスク |
|-----------|-------------------|--------|
| `ssh_agent_forwarding` | `git push` / `pull`（鍵そのものは渡らない） | 低：ソケットの転送のみ |
| `gh_token` | `gh pr create` などの GitHub CLI 操作、HTTPS での push | 中：トークンをエージェントが読める |
| `mount_container_sock` | コンテナ内からの docker-compose 操作（[DooD](docs/dood.md)） | 高：コンテナランタイム全体を操作できる |
| `mount_ssh` | SSH 鍵をコンテナにコピー | 高：秘密鍵がコンテナ内に置かれる |
| `mounts` | 任意のディレクトリをマウント | 設定次第 |

たとえば、push まではさせたいなら:

```yaml
ssh_agent_forwarding: true
```

PR の作成や docker-compose まで任せたいなら:

```yaml
ssh_agent_forwarding: true
gh_token: true               # ホストの `gh auth token` を GITHUB_TOKEN として渡す
mount_container_sock: true
```

以前の `mount_gh`（`~/.config/gh` を読み取り専用でマウント）も使えますが非推奨です。`gh_token` に移行してください。

### プロジェクト設定の信頼

プロジェクトの `.aw.yml` は、起動するプロファイルに次の設定を与えている場合、そのプロファイルを初めて起動するときに信頼するかどうかを聞いてきます。

`mounts`、`env`、`env_file`、`packages`、`dockerfile`、`image`、`worktree.on-create`、`worktree.on-end`、`mount_zellij`、`share_claude_projects: true`

見るのは `.aw.yml` のトップレベルと起動するプロファイル自身の設定だけで、別のプロファイルにしか書かれていない設定では聞かれません。承認はプロファイルごとに記録され、これらの設定の中身が変わるとまた聞かれます。

逆に `ssh_agent_forwarding`、`gh_token`、`mount_gh`、`mount_ssh`、`mount_container_sock` は確認の対象外です。他人のリポジトリで `aw` を起動する前には、`.aw.yml` にこれらが書かれていないか自分の目で確かめてください。

## 環境を育てる

### mise でランタイムを揃える

プロジェクトに `mise.toml` があれば、コンテナの起動時に `mise install` が走ります。

```toml
[tools]
node = "22"
python = "3.12"
```

`mise.lock` があれば、snapshot のビルドでもロックされたバージョンがそのまま入ります。コンテナとホストで同じバージョンを使いたいなら、lock をコミットしておくのが確実です。初回に `npm ci` などのセットアップまで済ませたい場合は、mise の `postinstall` フックが使えます（[パッケージ管理](docs/mise.md)）。

### OS パッケージは packages.txt に

```text
ripgrep
jq
tree
```

ワークスペース直下に `packages.txt` を置くと、起動時に足りないものだけ `apt-get` や `dnf` で入ります。OS ごとのコマンドの違いは aw が吸収します（パッケージ名そのものが違う場合は OS ごとにプロファイルを分けてください）。プロファイルの `packages:` と併用でき、内容はマージされます。

### aw build で焼き込む

構成が落ち着いてきたら、毎回のインストールを省きます。

```bash
aw build claude
```

ベースになるイメージ（公式イメージ、`image:` で指定したもの、OS パッケージや `dockerfile` があればそれをもとにビルドしたもの）の上で `mise install` を行い、その状態を `aw-build:<profile>-<hash>` として commit して、プロファイルに `image:` を書き戻します。以降の起動はインストールなしで始まります。

焼き込んだ mise 設定の指紋はイメージに記録されていて、起動のたびにワークスペースと照合されます。あとから `mise.toml` にツールを足しても、次の起動で足した分だけが入るので、毎回ビルドし直す必要はありません。

```bash
aw build claude --save my-image.tar               # tar に書き出す
aw build claude --push --registry ghcr.io/myorg   # レジストリに push
aw build claude --no-apply                        # 設定には書き戻さない
aw build claude --no-cache                        # テンプレートから作り直す
```

`--no-cache` でテンプレートからビルドし直すのは、`mise.toml`、`packages.txt`、`packages:`、`dockerfile`、`--include` などのビルド入力があるときだけです。何もなければ公式イメージをそのまま使います。

モノレポでは注意が必要です。`mise.toml` はカレントディレクトリから探しますが、イメージ名を書き戻す `.aw.yml` は git リポジトリのルートにあります。サブディレクトリごとに同じプロファイルで `aw build` すると、最後にビルドしたものが残ります。サブディレクトリごとにプロファイル名を分けてください。

### aw save で手作業ごと残す

宣言的に書くより、コンテナの中でいじった状態をそのまま残したいこともあります。

```bash
aw claude    # 起動して、中で sudo apt install や設定変更をする
aw save      # コンテナを起動したまま、別のターミナルで実行してコンテナを選ぶ
```

コンテナは終了すると reaper に削除されるので、`aw save` は動いている間に実行してください（プロファイルで `reaper: {keep-container: true}` にしていれば終了後でも保存できます）。

`.aw.yml` が更新され、次に同じディレクトリで起動するとそのイメージが使われます。`aw build` は設定ファイルから作る、`aw save` は手作業の結果を残す、という使い分けです。詳しくは [Build & Snapshot](docs/build-snapshot.md) にあります。

### 自分の Dockerfile を使う

既存のイメージを土台にしたいときは、プロファイルに `dockerfile:` を指定します。Playwright 用のブラウザを入れたイメージなどが作れます（[カスタム Dockerfile](docs/custom-dockerfile.md)）。

`aw init dockerfile` を実行すると、公式イメージを土台にした Dockerfile の雛形が `aw-docker/Dockerfile` に書き出され、`.aw.yml` のプロファイルに `dockerfile:` が設定されます。足したいものを書き加えて `aw build <profile>` を実行してください。

```yaml
profiles:
  playwright:
    launch: claude
    dockerfile: playwright-docker/Dockerfile
```

## 使い方

### 組み込みプロファイル

| プロファイル | ツール | OS |
|-------------|--------|-----|
| `claude`（デフォルト） | Claude Code | Debian 13 |
| `codex` | Codex | Debian 13 |
| `opencode` | OpenCode | Debian 13 |
| `cursor` | Cursor CLI | Debian 13 |
| `antigravity` | Antigravity CLI (`agy`) | Debian 13 |
| `shell` | bash | Debian 13 |
| `debian12-shell` | bash | Debian 12 |
| `ubi9-shell` | bash | UBI 9 |
| `ubi10-shell` | bash | UBI 10 |
| `ubuntu2604-shell` | bash | Ubuntu 26.04 |

### コマンド

```bash
aw [profile]                  # プロファイルを起動（省略時はデフォルト）
aw [profile] -- <command>     # ツールの代わりに任意のコマンドを実行
aw profiles                   # プロファイル一覧
aw login <tool>               # 認証（claude / codex / opencode / cursor / antigravity）
aw auth status <tool>         # 認証状態の確認
aw init                       # スターター設定を書き出す
aw init dockerfile [profile]  # 公式イメージを土台にした Dockerfile の雛形を書き出す
aw build <profile>            # イメージに焼き込む
aw save                       # コンテナの状態を保存
aw manifest <profile>         # Kubernetes マニフェストを生成
aw doctor                     # 環境の診断
aw recall                     # claude-recall から aw のコンテナで再開
aw update                     # セルフアップデート
```

`aw --recent` で過去に aw を起動したディレクトリから選んで起動でき、`-C <dir>` で場所を直接指定することもできます。選択 UI は aw に組み込まれているので fzf は要りません。

### worktree で並列に任せる

```yaml
profiles:
  wt:
    launch: claude
    worktree:
      base: origin/main
      on-create: "./scripts/setup.sh"
```

`aw wt` を実行するたびに `origin/main` から新しい worktree が作られ、その中でコンテナが起動します。`on-create` は起動前にホストで実行されます。worktree はホストに残るので、終わったら `git worktree remove` で消してください。

### claude-recall から再開する

[claude-recall](https://github.com/babarot/claude-recall) を `aw recall` で起動すると、選んだセッションが aw のコンテナで再開されます。recall 側の設定は要りません。仕組みとしては、`claude -r <id>` だけを `aw run -- claude -r <id>` に置き換える shim を PATH の先頭に差し込んでいます。それ以外の `claude` 呼び出しはホストの claude がそのまま動きます。

- `AW_RECALL_PROFILE=<name>` で再開に使うプロファイルを指定できます
- `AW_RECALL_MODE=auto` にすると、aw の設定があるフォルダのセッションだけコンテナで再開します
- 別のランチャーから recall を起動したい場合は `aw recall-shim install` で shim を置けます

### `.env` をそのまま使う

```yaml
profiles:
  claude:
    launch: claude
    env_file: .env          # 複数なら [.env, .env.local]
    env:
      LOG_LEVEL: debug      # 同じキーなら env: が優先
```

プロジェクトルートに `KEY=VALUE` 形式の `.aw-env` を置いても環境変数を渡せます。

## 設定

設定は次の順で重なり、後ろが勝ちます。

```
ビルトイン → ~/.config/aw/config.yml → .aw.yml
```

`.aw.yml` をリポジトリにコミットしておけば、チームの誰が `aw` を叩いても同じ環境でエージェントが動きます。

```yaml
default: claude
container_runtime: podman
ssh_agent_forwarding: true

profiles:
  claude:
    launch: claude
  codex:
    launch: codex
  wt:
    launch: claude
    worktree: {}
```

全オプションは[設定リファレンス](docs/configuration.md)を見てください。

## 使用例

### Vertex AI で Claude を使う

```yaml
profiles:
  claude-vertex:
    launch: claude
    env:
      CLAUDE_CODE_USE_VERTEX: "1"
      CLOUD_ML_REGION: "us-east5"
      ANTHROPIC_VERTEX_PROJECT_ID: "my-gcp-project"
    mounts:
      - source: "~/.config/gcloud"
        target: "/home/agent/.config/gcloud"
        mode: ro               # 省略時も ro
```

### エアギャップ環境に持ち込む

```bash
# ネットワークのある環境でビルドして tar に書き出す
aw build claude --no-apply --save my-image.tar

# 証明書や環境変数も一緒に焼き込める
aw build claude --no-apply \
  --include ./certs:/usr/local/share/ca-certificates \
  --env HTTP_PROXY=http://proxy.corp:8080 \
  --save my-image.tar

# 持ち込み先で
podman load -i my-image.tar
```

持ち込み先ではプロファイルに `image:` と `mise_install: false` を書いておけば、ネットワークなしで起動できます。

### 企業プロキシと CA 証明書

```yaml
build_env:
  HTTP_PROXY: "http://proxy.corp:8080"
  HTTPS_PROXY: "http://proxy.corp:8080"
  NO_PROXY: "localhost,127.0.0.1"
ca_cert: "~/certs/corp.pem"
```

`build_env` はイメージのビルド時に `--build-arg` として渡ります（`AW_` で始まるキーは内部用なので使えません）。`ca_cert` はツールのインストール前に `update-ca-certificates` または `update-ca-trust` で登録されます。

### CI やエージェントから aw を呼ぶ

trust の確認を対話なしで通すには `AW_TRUST_PROJECT=1` を付けます。

```bash
AW_TRUST_PROJECT=1 aw claude
```

これをシェルの設定に常時入れておくと、信頼していないリポジトリの `.aw.yml` まで通ってしまいます。必要な場面でだけ付けてください。

## Windows での注意

- 設定ファイル中のパスは `C:/certs/corp.pem` のようにスラッシュで書いてください。バックスラッシュは YAML のエスケープと衝突します。`~/` も使えます（`%USERPROFILE%` に展開されます）
- 設定ディレクトリは `%APPDATA%\aw` です
- Podman では SSH agent forwarding が使えません。Docker Desktop では `SSH_AUTH_SOCK` が設定されていれば動きます
- `aw update` は実行中のバイナリを上書きできずに失敗することがあります。その場合は Releases から zip を取り直してください
- `worktree.on-create` / `on-end` のフックは通常 `cmd.exe` で実行されます。Git Bash など `SHELL` が設定された環境では `sh -c` で実行されます
- UNC パス（`\\server\share`）はマウント元に使えません

## トラブルシューティング

### Podman のビルドで `Permission denied` になる

```
sd-bus call: Interactive authentication required.: Permission denied
```

systemd のユーザーセッションがないため、`crun` が cgroup を作れずに失敗しています。`sudo loginctl enable-linger $(whoami)` を一度実行すれば、再起動後も有効です。

### それ以外

まず `aw doctor` を実行してみてください。ランタイム、認証、プロファイル、reaper の状態をまとめて確認できます。

## ドキュメント

| ガイド | 内容 |
|--------|------|
| [設定リファレンス](docs/configuration.md) | 全オプション、マージの仕組み、Kubernetes マニフェスト |
| [認証ガイド](docs/authentication.md) | ツールごとの認証 |
| [コンテナ同期](docs/container-sync.md) | ホスト設定の同期、SSH、データの保存先 |
| [パッケージ管理](docs/mise.md) | mise によるツール管理、postinstall フック |
| [Build & Snapshot](docs/build-snapshot.md) | `aw build` と `aw save` |
| [プレビルドイメージ](docs/images.md) | 公式イメージのタグと pull の挙動 |
| [カスタム Dockerfile](docs/custom-dockerfile.md) | 独自イメージの作り方 |
| [DooD](docs/dood.md) | コンテナ内から docker-compose を使う |
| [コンテナ権限](docs/permissions.md) | UID/GID の扱いと bind mount 上のファイル所有者 |
| [v4 → v5 移行ガイド](docs/migration-v5.md) | v5 で変わった設定の移行 |

## アンインストール

```bash
rm ~/.local/bin/aw               # バイナリ（置いた場所に合わせて）
rm -rf ~/.agent-workspace        # 認証情報とステージング
rm -rf ~/.config/aw              # 設定（残したければ消さない）
podman images | grep aw-         # 残っているイメージを確認して podman rmi
```

## Acknowledgments

Originally forked from [hiragram/agent-workspace](https://github.com/hiragram/agent-workspace).
