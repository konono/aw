# コンテナ内のパッケージ管理

## 考え方

コンテナ上の AI エージェントは試行錯誤の中で `npm install`、`pip install`、`apt-get install` など様々なソフトウェアをインストールして問題を解決しようとします。使い捨てコンテナなのでそれ自体は問題ありませんが、**正解がわかったらその状態を再現可能にしたい**はずです。

`aw` のコンテナは [mise](https://mise.jdx.dev/) に対応しています。エージェントが試行錯誤で見つけた正解を `mise.toml` に落とせば、次回以降はコンテナ起動時に自動でインストールされ、チームメンバーの環境でもそのまま再現できます。

```
試行錯誤（コンテナ内で自由にインストール）
  ↓ 正解がわかったら
mise.toml にコミット
  ↓ 次回以降
コンテナ起動時に自動インストール → 誰でも同じ環境
```

## 自動インストールの条件

ワークスペースルートに `mise.toml` または `.mise.toml` があると、コンテナ起動時に `mise install` が実行されます。

> **Note:** `package_manager: devbox`（Nix + devbox モード）は廃止されました。設定に残っていると
> バリデーションエラーになります。組み込みテンプレートのイメージでは `devbox.json` は読まれません。
> 同等の構成は `mise.toml`、プロファイルの `packages`、または[カスタム Dockerfile](custom-dockerfile.md)
> で表現してください（カスタム Dockerfile なら自前で devbox を入れることもできます）。
> 詳細は [v4 → v5 移行ガイド](migration-v5.md)。

## mise を使う場合

### mise.toml の例

```toml
[tools]
node = "22"      # Claude Code に必要
python = "3.14"
go = "1.25"
gh = "latest"
```

プロジェクトに合わせて不要なツールを削除してください:

```bash
# Python プロジェクト — node（Claude Code 用）と python のみ
cat > mise.toml << 'EOF'
[tools]
node = "22"
python = "3.14"
EOF
```

### install タスク

`mise.toml` に `install` タスクが定義されていれば、ツールインストール後に自動実行されます:

```toml
[tools]
node = "22"

[tasks.install]
run = "npm ci"
```

### 起動前のセットアップ（postinstall hook）

Dockerfile に固める前の試行錯誤の段階で、「claude などを起動する前に毎回セットアップ用のスクリプトを流したい」場合は、mise の [hooks](https://mise.jdx.dev/hooks.html) の `postinstall` を使えます。`aw` 側の設定は不要で、すべて `mise.toml` に収まります。

```toml
[tools]
java = "temurin-25"
uv = "0.13"

[env]
TOOLS_DIR = "{{config_root}}/tools"

[tasks.setup]
description = "外部ツールのダウンロード・展開"
run = "bash {{config_root}}/scripts/setup.sh"

[hooks]
postinstall = "mise run setup"
```

コンテナ起動時の `mise install` の後に hook が実行され、そのあとで claude などが起動します。

| 項目 | 動作 |
|---|---|
| 実行タイミング | 起動時の `mise install` の直後（起動コマンドより前） |
| 実行頻度 | インストール対象がない場合も含め、`mise install` のたびに毎回 |
| 作業ディレクトリ | ワークスペース |
| 環境 | `[tools]` のツールが PATH にあり、`[env]` も有効。`mise run <task>` も呼べる |
| 成果物 | ワークスペース内に置けばホスト側に残る |

注意点:

- **hook が失敗しても起動は止まりません。** mise は警告（`mise WARN Postinstall hook ... failed`）を出すだけで `mise install` は成功扱いになり、そのまま claude などが起動します。セットアップの失敗はログで確認してください
- **毎回実行されます。** スクリプトは「済んでいればスキップする」冪等な作りにしてください。ダウンロード先をワークスペース内（上の例では `tools/`）にすると 2 回目以降は速くなります。生成物は `.gitignore` に入れておくのがおすすめです
- **`aw build` で焼き込んだ後は起動時に実行されません。** 指紋が一致すると起動時の `mise install` 自体がスキップされるためです（`mise_install: false` の場合も同様）。新しく clone したリポジトリや worktree ではセットアップされないまま起動するので、その場合は `mise run setup` を手動で実行してください
- **`aw build` の最中にも実行されます。** スナップショットもワークスペース（`/workspace`）で `mise install` するので、`{{config_root}}` はワークスペースを指し、スクリプトはそのまま見つかります。ただしスナップショット中のワークスペースは読み取り専用です。成果物を `$HOME` 配下などワークスペースの外に置けば、イメージに焼き込まれ、以降の起動では hook を実行せずに使えます（[Build & Snapshot](build-snapshot.md#hookpostinstall-など) 参照）
- **ホストで `mise install` したときも実行されます。** hook は `mise.toml` に書かれているためです。ホスト側で実行したくない場合は、スクリプト側で `AW_USER` 環境変数（`aw` のコンテナ内でだけ設定される）の有無を見て分岐してください

hook はあくまで試行錯誤の段階のための手段です。セットアップ内容が固まったら、[カスタム Dockerfile](custom-dockerfile.md) に移してイメージに含めてください。

> 上記の動作は、`aw` に同梱している mise（2026.12.6）で確認したものです。

### ワークスペース mise.toml

ワークスペースルートに `mise.toml`（または `.mise.toml`）を配置すると、コンテナ起動時にエントリポイントが自動的にツールをインストールします。構成が固まったら `aw build` でイメージに焼き込むと、起動時のインストールをスキップできます。

> **Note:** `~/.config/aw/mise.toml` によるグローバル設定は廃止されました。ワークスペースの mise.toml またはプロファイルの `packages` フィールドを使用してください。

## キャッシュ

mise でインストールされたツールはコンテナ内に保存されるため、コンテナ破棄時に消えます。起動のたびに再インストールが実行されます。

構成が固まったら `aw build` でインストール済みの状態をイメージに焼き込むことで、起動時のインストールをスキップできます:

```bash
aw build claude
```

`aw build` は焼き込んだ mise 設定の指紋をイメージに記録します。起動時に設定が
変わっていなければ `mise install` を呼ばずに起動し、`mise.toml` を編集した起動では
通常どおりインストールが走ります。設定を変えても常にスキップしたい場合は
`mise_install: false` を明示してください。判定の詳細と指紋の対象範囲は
[Build & Snapshot](build-snapshot.md#mise-install-のスキップ判定) を参照してください。

> **ツールを削除した場合**: `mise.toml` からツールを消しても、イメージに焼き込み済みの
> バイナリは残ります。イメージから取り除くには `aw build` で作り直してください。

`mise.lock` をコミットしておくと、`aw build` は lock に書かれたバージョンをそのまま
イメージに入れるので、手元の `mise install` と同じ環境になります。`mise.toml` を変えて
lock を更新していない場合は `aw build` が失敗するので、手元で `mise install` して lock を
更新してください（[Build & Snapshot](build-snapshot.md#mise-install-の実行場所と-miselock)
参照）。
