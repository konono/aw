# 認証ガイド

`aw auth` は、**ホスト側にツールがインストールされていなくても、コンテナ内で認証を実行するためのコマンド**です。

## 基本コマンド

```bash
aw auth login claude       # Claude を認証
aw auth login codex        # Codex を認証
aw auth login opencode     # OpenCode を認証
aw auth login cursor       # Cursor CLI を認証
aw auth login antigravity  # Antigravity CLI を認証
aw auth status claude      # 認証状態を確認
aw auth logout claude      # ログアウト
aw login claude            # aw auth login claude の短縮形
```

`--profile` なしの場合はコンテナ（OS 未指定時は Debian 13）で実行し、`defaults` のイメージ関連設定（`os` / `image` / `dockerfile` / `image_pull_policy` / `container_runtime` / `container_user` / `ca_cert` / `build_env`）だけを引き継ぎます。

`--profile <name>` を付けると、特定プロファイルの env / mounts / runtime を使って認証を実行できます。

> **注意:** `auth` は token や API key を YAML に保存する場所ではありません。

## ツール別の詳細

### Claude

`aw auth login claude` は `claude auth login` を実行します。Claude CLI の認証状態は `~/.agent-workspace/claude/` 経由で共有されるため、いったんコンテナで認証すると、他の Claude コンテナプロファイルでもその状態を再利用できます。

**外部認証（Vertex / Bedrock / API key）を使う場合:**

`CLAUDE_CODE_USE_VERTEX=1` や `ANTHROPIC_API_KEY` のような外部認証を使う場合は、`aw auth` ではなく `env` / `mounts` で管理してください。

### Codex

`aw auth login codex` は既定で `codex login --device-auth` を実行します。コンテナや Podman machine ではブラウザコールバックより安定するためです。

設定可能なオプション:

| オプション | 値 | 説明 |
|-----------|-----|------|
| `auth.codex.login_mode` | `browser` / `device` / `api-key` / `access-token` | ログイン方式 |
| `auth.codex.credentials_store` | `file` / `keyring` / `auto` | 認証情報の保存先 |
| `auth.codex.seed_from_host` | `if_missing` / `always` / `never` | ホストから認証情報をコピーするタイミング |

コンテナでは `cli_auth_credentials_store = "file"` を既定にし、`auth.json` はホストから毎回上書きせず、必要時だけ seed します。

### OpenCode

`aw auth login opencode` は `opencode auth login` を実行します。`auth.opencode.provider` / `auth.opencode.method` を設定すると対話プロンプトを減らせます。`aw auth status opencode` は `opencode auth list` を実行します。

### Cursor

`aw auth login cursor` はコンテナ内で `agent login` を実行します。ログインした結果は `~/.agent-workspace/cursor/` に保存され、次回以降の起動でも使われます。API キーで使う場合は `env: CURSOR_API_KEY` を設定し、`auth` を省略できます。`auth.on_launch.check` は Cursor では未対応です。

aw はホストの Cursor のトークン（macOS の Keychain や `~/.config/cursor/auth.json`）を読みません。以前のバージョンは起動時に Keychain から `security find-generic-password` でトークンを取り出してコンテナに渡していましたが、別アプリの認証情報を取り出すこの動きはセキュリティ製品に情報窃取として検知されるおそれがあるため廃止しました。以前のバージョンでステージに作られた `~/.agent-workspace/cursor/auth.json` はそのまま使われます。

`aw manifest` でも Cursor のトークンは自動では取り込みません。環境変数 `CURSOR_API_KEY` があれば Secret に入ります。それ以外の方法で認証情報を渡す場合は `kubernetes.secrets` に明示してください。

### Antigravity

`aw auth login antigravity` は既定でコンテナ内で `agy login --no-browser` を実行します。コンテナにはブラウザがないため、表示された URL をホストのブラウザで開いて認証コードを貼り付けてログインします。ログインした結果は `~/.agent-workspace/antigravity/` に保存され、次回以降の起動でも使われます。

設定可能なオプション:

| オプション | 値 | 説明 |
|-----------|-----|------|
| `auth.antigravity.login_mode` | `no-browser` / `browser` | ログイン方式（既定: `no-browser`） |
| `auth.antigravity.login_args` | 文字列配列 | `agy login` に追加する引数 |

`aw auth status antigravity` は `agy login --status` を、`aw auth logout antigravity` は `agy logout` を実行します。`auth.on_launch.check` にも対応しています。

**外部認証（Gemini API key / GCP ADC）を使う場合:**

`GEMINI_API_KEY`（`settings.json` の `"modelProvider": "gemini"` と併用）や `AGY_ADC_AUTH=true`（GCP ADC と併用）を使う場合は、`auth` を省略して `env` / `mounts` で管理してください。`aw manifest` では `GEMINI_API_KEY`、`GOOGLE_GEMINI_BASE_URL`、`AGY_ADC_AUTH` および `~/.config/gcloud/application_default_credentials.json` が自動的に Secret に取り込まれます。

aw はホストの Antigravity の認証情報（OS キーリング、`~/.gemini/antigravity-unified-session`、`~/.gemini/antigravity-cli/antigravity-oauth-token`）を読みません。

## `auth.on_launch.check`

これは `aw auth login` の設定ではなく、**通常の `aw <profile>` 起動直前に認証状態をチェックする設定**です。

| 値 | 動作 |
|----|------|
| `none` | 何もしない |
| `warn` | 未認証なら警告を出して続行 |
| `require` | 未認証なら起動を停止 |

`auth.on_launch.check` は **status check のみ**であり、ログインを自動実行しません。CLI 管理の browser/device login に対して使う想定で、Vertex / Bedrock / API key のような外部認証プロファイルには付けないでください。
