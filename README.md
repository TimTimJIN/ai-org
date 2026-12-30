# ai-org

## 定期実行と配布前の検証

Claude の順番表と担当別計測は [turn](turn/README.md) で管理する。変更・レビュー・履歴の参照には本体の案件と Git を使う。Go モジュールは独立しており、本体の全体検証に turn の vet と全試験も含める。運用中の設定、認証ファイル、実行記録はリポジトリに置かない。

本体の配布前には native で `go run ./cmd/check -embedded` を実行する。全体検証でも同じ確認を行う。Git の差分に出ない改行差でも埋め込みデータは変わるため、HEAD の配布形式との不一致で停止する。変更前の内容を保全して差を確認し、今回の変更をコミットしてから再検証する。配布時は独立コピーでもビルドしてハッシュを照合する。

並行読取試験が失敗した場合は受入を止め、時間切れの発生段階、記録の読取エラー、中間状態のどれかを記録して再審査する。認証値や案件本文は記録しない。

Claude・Codex・ChatGPT などのAIが、役割を分けて同じ仕事を進めるための基盤（旧称 app-relay／AI Workspace Hub）。
案件ごとに目的と受け入れ条件を決め、編集権で同時編集を防ぎ、停止・再開、独立レビュー、引き継ぎを記録する。

設計や開発方針を決めるときは、長期方針 [docs/VISION.md](docs/VISION.md) を先に読んでください。技術・組織構造・学習方法・`AGENTS.md` 自体も、AIの進化に応じて見直します。見直しが正式に反映されるまでは、現行の権限と停止手順を守ります。

## 構成

ChatGPT向けMCP拡張を `extensions/mcp/` に追加しました。OAuth/PKCE、プロジェクトごとの権限、案件登録・非同期調査・進捗・成果物・停止再開・監査を専用Python環境で提供します。[接続・運用ガイド](docs/MCP.md) と [検証記録](docs/MCP_VERIFICATION.md) を参照してください。公開HTTPS接続とモデル実行の準備が残る検証版です。

| 場所 | 中身 |
| --- | --- |
| `hub/` | 中核のコード（案件、編集権、停止・再開、レビュー、受信箱、案件画面）と自動テスト。旧 ChatRelay の試作（`app.py`、`core.py`、`native.py`、`uia.ps1`）も当面ここに置く |
| `hub/ai_org.py`、`hub/session.py` | 作業コマンド（中核）：start／status／pause-ack／finish／guard |
| `extensions/dev/` | 開発向けの拡張：git フック、Claude Code の編集前フック、検証コマンドとの連携 |
| `extensions/relay/` | 対話中継の拡張：Claude・Claude Code・ChatGPT・Codex の間で、計画・実装・レビュー・相談を自動で回す（次の行き先は ai-org が決める。人が止められる） |
| `extensions/autopilot/` | 自動運転の拡張：人がいない時間も、決めた予定で案件の作業を relay（cli）で進める。人はいつでも止められ、止まったら勝手に再開しない |
| `legacy/forward.py` | 旧来の配置から使う版へ中継するスクリプト（下記） |
| `docs/` | 利用ガイド（`WORKSPACE_HUB.md`）、引き継ぎ形式、移行記録など |

中核は開発以外の仕事（資料作成・調査など）にも使えるよう、汎用に保つ。開発向けの機能（git フック、編集前フック、開発フォルダーでの必須化）は拡張として別に作る（予定）。

## データの置き場所

コードとデータを分ける。データの正本はローカルのデータフォルダーで、git には入れない。

- 環境変数 `AI_ORG_DATA` でデータフォルダーを指定する。中身は `cases`、`inbox`、`data`、`knowledge-vault`、`work-test`。
- 未設定のときは、コードと同じフォルダーに `cases` がある旧来の配置だけを受け付ける。どちらでもなければ止まる（リポジトリの中に案件記録を作らない）。
- このPCのデータフォルダーは `Documents\ChatGPT\AI駆動×AI駆動\app-relay`。Notion・Google Drive には、利用者が指示したときに人向けの写しを出す（予定）。

## 旧コマンドとの互換

データフォルダーに `legacy/forward.py` を `workspace_hub.py`・`hub_ui.py` などの名前で置くと（一覧は `docs/MIGRATION.md`）、
`python ../../workspace_hub.py claim ...` などの旧コマンドと案件画面の起動用 `.cmd` が、そのまま使う版で動く。
使う版の場所は、データフォルダーの `ai-org-home.txt` に書く（ないときだけ環境変数 `AI_ORG_HOME`）。データの置き場所は、常に中継スクリプトのあるフォルダー。

## 開発する版と使う版

- このリポジトリのクローンで開発し、テストとレビューを通した版にタグ（例：`v0.1.0`）を付ける。
- 使う版は、タグを独立に clone した別のフォルダー（例：`%LOCALAPPDATA%\ai-org\v0.1.0`）。データフォルダーの `ai-org-home.txt` がそこを指す。開発用のクローンには依存しない。
- 開発中の変更が、使っている案件にすぐ効かないようにするため。戻すときは `ai-org-home.txt` を前の版に向ける。手順は `docs/MIGRATION.md`。

## 作業コマンド（中核）

基盤の手順（work-state → claim → confirm-direction → 作業 → STATUS 更新 → release）を1つずつのコマンドにした。
本人確認はトークンファイルで行う。トークンファイルは会話ごとに別の場所に置き、作業中だけ保持し、中身を表示・転記しない。

データフォルダーは `AI_ORG_DATA`、なければ利用者の設定（`%USERPROFILE%\.ai-org\config.json` の `data`）で決まる。どちらもなければ、データフォルダーの作業コマンド（`<データフォルダー>\ai_org.exe …`、案件フォルダーからは `..\..\ai_org.exe …`）を使う。

| いつ | コマンド（`<データフォルダー>\ai_org.exe …`） |
| --- | --- |
| 作業の前 | `start --case <案件ID> --agent "<担当とセッション名>" [--token-file <パス>]`：停止中・他の会話が保持中なら止まる。claim し、再開済みの案件なら方針確認を記録し、方針と担当予定（今回の実装担当・レビュー担当）を表示する。担当予定でレビュー担当になっている AI が start すると注意を出す（止めはしない） |
| 途中 | `status --case <案件ID> [--token-file <パス>]` |
| 停止要求が出たとき | `pause-ack --case <案件ID> --token-file <パス>` |
| 作業の後 | `finish --case <案件ID> --token-file <パス>`：案件の STATUS.md 冒頭の「更新」行が今日でなければ止まる（`--status-unchanged` で省略可）。release してトークンを消す。担当予定が「交互」なら、実装担当が `--turn-done`（実装とレビューを終えた）を付けて終えたときだけ、実装とレビューを入れ替える。作業の途中で会話を終えるときは付けない |
| 確認だけ | `guard --case <案件ID> --token-file <パス>`：書き込んでよければ 0、だめなら 1 |
| 写しを作る | `report [--out <ファイル>]`：全案件の状態・編集権・担当予定・STATUS の更新日・レビュー記録の数を Markdown の表にする。Notion・Drive への反映は、利用者の指示を受けた担当がこの出力を使って行う（コマンド自体は外部に書き込まない。トークンやログは含めない） |
| 要対応の一覧（Go版のみ） | `attention [--json]`：利用者の判断待ち、停止、保留、未反映のコメントなどを全案件から集める。STATUS.md の「## 利用者の判断待ち」の箇条書きを読む。項目の先頭に「（済）」を付けるのは、全部に答えが出たときだけ |
| 全体の進捗とトークン（Go版のみ） | `progress [--all]`：実行中（案件・担当・段階・経過・最後の連絡）、利用者待ち、保留、次の作業、Phaseごとの完了、利用枠、日・案件・会話ごとのトークンを表示する。`desktop` の画面でも、案件を選んでいないときに同じ内容を出し、開いている間は自動で更新する。読み取りだけで、モデルを呼ばない。会話と案件の対応と「換算」は推定値 |
| 依頼の整理の検査（Go版のみ） | `intake --request <依頼文> --record <整理のJSON> [--answers <回答>]`：AI が分けた「明示条件・推測・未決事項」を調べ、依頼文にない引用、影響の大きい推測、利用者に聞くべき判断、整理から漏れた文を示す。残りがあれば失敗終了する。利用者の回答は質問と組にして別のファイルに書き、`--answers` で渡す（依頼文は書き換えない） |
| 一括依頼の検査（Go版のみ） | `batch --request <依頼文> --record <分割のJSON> [--answers <回答>] [--queue]`：AI が複数の案件に分けた結果を、引用と並べて示す。停止の依頼、重複、依存の誤り、漏れた文があれば失敗終了する。確認事項がないときだけ `--queue` で新規分を受信箱に入れる（案件にするには confirm-draft が必要） |
| 成果物のプレビュー（Go版のみ） | `preview --case <ID> [--file <名前>]`：案件の outputs の一覧と、先頭 64KB から作る要約を示す。ファイルを実行・展開せず、鍵らしい文字列を伏せる |
| 案件のひな形（Go版のみ） | `template list`、`template draft --id web --value subject=<対象> [--queue]`：開発・調査・資料作成・ウェブページの完成条件と確認手順から下書きを作る。`--queue` で受信箱に入れる（案件にするには confirm-draft が必要） |
| 完成条件の判定（Go版のみ） | `acceptance --case <案件ID> [--json \| --template]`：完成条件の1文ごとに、案件の `outputs/acceptance.json` の記録と根拠のファイルを突き合わせる。全部に根拠がなければ「未確認」として失敗終了する。`--template` でひな形を出す。「と」「および」で結んだ要求は、担当が引用（part）を分けて根拠を付ける。レビューと受入の承認の代わりにはならない |

- Claude Code は、`--token-file` に会話用の一時フォルダー（scratchpad）の `ai-org-<案件ID>.token` を指定する（編集前フックがそこを探す）。
- Codex など：`--token-file` を省くと、一時フォルダーの `ai-org\` に一意の名前で作られ、パスが表示される。それを会話の中だけで案件ごとに保持する。新規取得は環境変数 AI_ORG_TOKEN_FILE を保存先に使わない。明示した保存先が既にある場合は上書きせず中止する。同じ案件の取得済みトークンは環境変数でも照合できる。
- 担当名は、会話を区別できるよう識別子を含める（例：`Claude Code ai-org ea39bc9a`）。交互の入れ替えは担当名の先頭の「Codex」「Claude」で実装担当を見分けるので、担当名はこのどちらかで始める。
- 交互（担当予定）：Codex・Claude Code のどちらから操作しても同じになるよう、入れ替えは中核の release（`ai_org.py finish`、`dev.py finish`、`workspace_hub.py release` が共通に通る）で行う。実装担当が `--turn-done` を付けて編集権を返したときだけ入れ替え、付けないとき・レビュー担当・見分けられない担当名・ROLES.json が読めないときは入れ替えない（編集権は必ず返す）。文脈切れや日をまたぐ中断で会話を終えても、番は変わらない。レビューは編集権を返す前に受ける。新しい案件は交互が既定で、既存の案件は案件画面の「交互」にチェックを入れて保存する。recover（異常終了した会話の編集権の復旧）では入れ替えない。交互に対応していない旧版（v0.2.2 まで）は、finish で入れ替えず、画面で担当予定を保存すると交互の設定を消す。版を切り替えるときは、Codex・Claude Code・案件画面の使う版を同時に切り替える。

## 開発向けの拡張（extensions/dev）

開発リポジトリの直下に `.ai-org.json` を置き、案件と結び付ける。

```json
{"case": "case-…", "data": "C:\\…\\app-relay",
 "status_files": ["STATUS.md"], "check": ["powershell", "-NoProfile", "-File", "tools/check.ps1"]}
```

- git フック：`git config core.hooksPath <使う版>/extensions/dev/githooks`。コミット（prepare-commit-msg）と push（pre-push）の前に、環境変数 `AI_ORG_TOKEN_FILE` のトークンを照合し、停止中・編集権なし・方針確認前・記録が壊れているときは止める。利用者自身の作業は `AI_ORG_SKIP_CLAIM_CHECK=1` で確認を省ける。
  - prepare-commit-msg は、通常のコミット、マージ、cherry-pick、revert のすべてで呼ばれ、`--no-verify` でも飛ばされない。
  - 結び付けの根拠は、git の設定 `ai-org.case`（register が書く。ブランチに左右されない）→ 作業ツリーの `.ai-org.json` → 直前のコミットの `.ai-org.json` の順。結び付ける前からあるブランチや orphan ブランチ、結び付けを消すコミットでも確認を外せない。git の設定と `.ai-org.json` の案件が食い違えば止める。
  - pre-commit（固有の整形ツールが動く前に止める）と pre-applypatch（`git am`）でも確認する。通常のコミットでは pre-commit と prepare-commit-msg の2回確認する（約0.5秒増える）が、片方を飛ばす経路（`--no-verify`、マージ、cherry-pick）があるため、意図して両方に置いている。
  - Claude Code の編集前フックも、`.ai-org.json` のない作業ツリーでは git の設定 `ai-org.case`（または直前のコミットの `.ai-org.json`）で結び付けを確かめる。手で `.ai-org.json` を置いたリポジトリには、git フックが動いたときに git の設定を補う。
  - リポジトリ固有のフックは、クライアント側・サーバー側の主な種類を続けて呼ぶ。呼ぶ先は共通の `.git/hooks`（worktree でも同じ）。以前から `core.hooksPath` で別の置き場を使っていたリポジトリは、その場所を `git config ai-org.chainHooksPath <置き場>` に移す。置き場が見つからないときは注意を表示する。
  - 頻繁に動く reference-transaction と post-index-change は、git の操作が大きく遅くなるため包まない。git の共通設定で ai-org のフックを使うと、これら2種類のリポジトリ固有のフックは動かない。
  - リポジトリで `core.hooksPath` を個別に設定していると、git の共通設定より優先され、ai-org のフックは動かない。
- Claude Code の編集前フック：PreToolUse（Edit／Write／NotebookEdit）で `python <使う版>/extensions/dev/dev.py claude-guard` を呼ぶ。設定では `"command": "python"`、`"args": [<dev.py のパス>, "claude-guard"]`、`"onFailure": "block"` とし、フック自体が動かないときも止める（`onFailure` に対応した Claude Code の版が必要）。
  - 案件と結び付いたリポジトリと案件フォルダーへの書き込みを、その会話が編集権を持つときだけ許す。案件フォルダーは、データフォルダーの設定に頼らず `…\cases\case-<32桁>\` の形で見分ける。`\\?\` や `\\localhost\C$\` の形のパスも通常の形に直してから判定する。
  - サブエージェントの書き込み、ROLES.json と `.editing` への書き込みは常に止める。想定外のエラーでも止める。
- ブランチごとの編集権（子の作業コピー）：1つのリポジトリで、子案件を別の作業コピーとブランチに分けて進める。親案件の編集権で、元の作業コピーから登録・解除する。子の案件を誰かが編集中なら登録も解除もしない。
  - 登録：`ai-org.exe dev branch add --project <元の作業コピー> --case <子案件ID> --topic <英小文字の題> --path <元の外の新しい絶対パス> --token-file <親のトークン>`。`git worktree` とブランチ `case/<8桁>-<題>` を作り、親案件フォルダーの `branches.json` に記録する。このファイルは直接編集しない。最初の登録で共有の git 設定に印（`ai-org.branches=1`）を付け、印があるのに記録がなければ、親も子も止める（控えから戻し、`git worktree list` と照合する）。戻した記録に、子の形のブランチを開いた別の作業コピーが載っていないときも止める。
  - 解除：`ai-org.exe dev branch remove --project <元の作業コピー> --case <子案件ID> --token-file <親のトークン>`。未コミットのファイルや無視の対象のファイル（`.env` など）、assume-unchanged・skip-worktree を付けたファイルが残っていれば止まる。ブランチとコミットは残すので、同じ案件を登録し直すときは別の題にする。
  - 子の作業コピーでの編集・コミット・finish には子の編集権が要る。push と元の作業コピーには親の編集権が要る。子はルートの `STATUS.md`・`AGENTS.md`・`CLAUDE.md`・`.ai-org.json` を変えない（finish もリポジトリの STATUS を見ない）。下位フォルダーの同じ名前のファイルは変えてよく、統合する親が確かめる。
  - 登録と違うブランチ、切り離した HEAD、子のブランチを別の場所で開いた場合、記録を読めない場合は、親の編集権に切り替えず止める。
  - 限界：`git update-ref` や `git branch -f` は commit・push のフックを通らず、この仕組みだけでは止まらない。`git stash` は作業コピーの間で共有されるため使わない。子では統合（merge）のコミットを作れない。統合は親が行う。早送り（fast-forward）の merge はコミットを作らずフックを通らないので、子では親のブランチの取り込みにだけ使い、取り込む内容は親が決める。作成が途中で落ちて解除できないときは、親が `git worktree list --porcelain` で場所と locked の理由（initializing）を確かめ、中身も確かめてから `git worktree remove -f -f <場所>` を実行し、もう一度 remove で登録を外す。一覧にその場所がなければ、remove だけで登録を外せる。
- 終了：`python <使う版>/extensions/dev/dev.py finish --project <リポジトリ> --token-file <パス>`。編集権の照合 → 途中の merge・rebase などがないことの確認（最後にも行う）→ 検証コマンド（30分で打ち切り）→ リポジトリの STATUS（`--status-unchanged` で省略）→ 未コミット → 中核の finish（案件の STATUS は `--case-status-unchanged` で省略、番を終えて交互に入れ替えるなら `--turn-done`）。

### 必須化（利用者の設定）

`%USERPROFILE%\.ai-org\config.json`（環境変数 `AI_ORG_CONFIG` で場所を変えられる）がある場合だけ働く。

```json
{"dev_roots": ["C:\\Users\\…\\2_programing\\git"], "exclude": [], "data": "C:\\…\\app-relay"}
```

- `dev_roots` の下で、案件と結び付いていない（`.ai-org.json` がない）リポジトリへの書き込み（Claude Code）とコミット・push（git フック）を止める。`exclude` の下と、`dev_roots` の外には効かない。
- 案件の確定（画面なし）：`python <使う版>/hub/workspace_hub.py confirm-draft --draft <下書きID> --agent "<担当名>" [--plan claude-implements|codex-implements] [--no-alternate]`。受信箱の下書きを、内容を変えずにそのまま案件にする（担当予定の既定は画面と同じ）。MCP 経由で登録された下書きも確定できる（利用者の方針：ai-org は主に Claude・ChatGPT から操作し、画面は主に一時停止に使う）。ChatGPT などからは MCP の `confirm_case` で確定する（`docs/MCP.md`）。確定した担当名は TASK.json の `confirmed_by` に残る（ROLES.json の `changed_by` は担当予定の保存や交互の入れ替えで上書きされる）。
- 新しい開発の始め方：下書きを受信箱に置く → AI が confirm-draft（ChatGPT などは MCP の confirm_case）で確定（案件画面でも確定できる） → `ai_org.exe start` → `python <使う版>/extensions/dev/dev.py register --project <リポジトリ> --case <案件ID> --token-file <パス> [--status-file STATUS.md] [--check-json "[…]"]`。register は、その案件の編集権を持つ会話だけが行え、既存の `.ai-org.json` は上書きしない。
- 全リポジトリに効かせるには、git の共通設定 `core.hooksPath` を `<使う版>/extensions/dev/githooks` に、Claude Code のユーザー設定に編集前フックを入れる。いずれも利用者の設定の変更なので、項目ごとに利用者の確認を得る（`docs/MIGRATION.md` の段階3）。

### 防げない範囲

- 同じ Windows ユーザーで動く会話どうしは、互いのトークンファイルを読める。防げるのは、取り忘れ・返却後の書き込み・別の会話が保持中の書き込み・異常終了した会話からの自動引き継ぎといった事故で、故意のなりすましは防げない。
- Claude Code の編集前フックは Edit／Write／NotebookEdit だけが対象。シェルからの書き込みは、開発リポジトリなら git フックが最後の確認になるが、案件フォルダー（ROLES.json、`.editing` を含む）は git で管理していないので、シェルからの書き込みは確認を受けない。サブエージェントは親と同じ一時フォルダーを使うので、シェルからの作業コマンドや git をサブエージェントに任せない。
- Codex・ChatGPT には編集前フックがない。ファイルの書き込みは止められず、コミット・push の時点で止まる。
- フックを通らない git の操作（`commit-tree` と `update-ref`、`branch -f`、`reset`、fast-forward のマージなど）は止められない。これらはコミットを新しく作らずにブランチや作業ツリーを動かす。push の時点で確認を受けるが、手元の作業ツリーの変更は止められない。
- `report` の写しには、既定では案件名、保持者名、進行、担当予定、STATUS の更新日、レビュー記録の数だけが載り、STATUS の「状態」欄（自由記述）は載らない。`--include-status` を付けると「状態」欄も載る（200文字まで、認証情報らしい長い文字列は伏せ字）。短いパスワードなどは見分けられないので、付けるのは STATUS に機密がないことを確かめたときだけにする。
- フック設定の変更による回避は止められない（`--no-verify` は prepare-commit-msg を飛ばせないので、コミットは止まる）。

## 対話中継の拡張（extensions/relay）

Claude と Codex に、実装とレビューを自動で交互に依頼する。人が止められることを前提にした仕組みで、中継は AI に1通送る前と、返答を待つ間（数秒ごと）に、次のどれかに当たれば止まる。

- 案件画面の「一時停止を要求」（案件の停止・再開の記録）
- 停止ファイル（`python <使う版>/extensions/relay/relay.py stop --case <案件ID>`。再開は `clear-stop`）
- 1ラウンドのレビューの往復の上限（`--max-reviews`、既定4）・全体の時間の上限（`--max-minutes`、既定180分）・1通の返答を待つ上限（`--turn-minutes`、既定60分）
- AI の「進められない」（`RELAY: BLOCKED`）、終わりの印のない返答、別の依頼の relay-id が付いた印、想定外の印

行き先は4つ：Claude（チャット）、Claude Code、ChatGPT（チャット）、Codex。次の行き先は、規則（`extensions/relay/router.py`）が決め、毎回「次は○○で△△：理由」と表示して記録に残す。

- 計画：実装担当と別の会社のチャットに先に頼む（Claude Code が実装なら ChatGPT、Codex が実装なら Claude）。別の視点を入れるため。チャットがなければ同じ会社のチャット、どちらもなければ計画を省く（`--no-plan` でも省く）。
- 実装・コードレビュー：担当予定どおり（下の流れ）。
- AI の提案：実装・レビューの AI は、返答の最後を `RELAY: CONSULT`（チャットの AI に相談したい。本文が相談の文）や `RELAY: REPLAN`（計画をやり直したい）にできる。規則は上限（相談2回・計画2回／ラウンド）と行き先の有無を見て、通すか断るかを決める。断ったときは理由を添えて同じ AI に戻す。相談の答えは、相談した AI に戻る。
- チャットの AI はファイルを触れない前提で、案件の目的と依頼の文だけを渡す。編集権は取らない。

1ラウンドの流れ（担当は案件の担当予定 ROLES.json に従う。計画のあと、承認まで指摘がなければ、送るのは実装担当とレビュー担当に1通ずつ）：

1. 実装担当：`ai_org.exe start` で編集権を取り、実装・検証・コミット（push はしない）、STATUS を「レビュー待ち」に更新、`finish`（`--turn-done` なし）で編集権を返す → `RELAY: READY_FOR_REVIEW`
2. レビュー担当：読み取りだけで `git diff <開始時のコミット>..HEAD` を確かめ、指摘を1回で出し切る（字数・件数の上限なし。同じ種類の穴はまとめ、起こりやすさと確かめた観点も書く） → `RELAY: APPROVED` か `RELAY: CHANGES_REQUESTED`
3. 指摘があれば、実装担当が start し直して直し、同じく finish して 1 の印を返す（往復）
4. 承認されたら、中継が中核の入れ替え（`finish --turn-done` と同じ処理）を行う。実装担当が編集権を持ったままなら入れ替えずに止まる。次のラウンドは実装とレビューが入れ替わる（`--rounds N`、2ラウンド目以降の依頼は案件の STATUS.md の「次の作業」。前のラウンドの承認を STATUS に反映するよう依頼文で伝える）。

レビューの間は誰も編集権を持たないので、レビュー担当が見る内容は変わらない。最後のラウンドの STATUS は「レビュー待ち」のまま残る（承認は中継の記録にある）。

送った文と返答は、すべて案件フォルダーの `relay\<実行ID>\`（`transcript.md`、`events.jsonl`）に残る。同じ案件で中継は同時に1つだけ（`relay\RUNNING`）。

```
python <使う版>/extensions/relay/relay.py run --case <案件ID> --project <作業フォルダー> --task "<依頼>" ^
  --claude-code-title "<Claude Code の会話名>" --codex-title "<Codex の会話名>" [--rounds 2]
  （チャットの会話名 --claude-chat-title・--chatgpt-title は省略でき、省略すると使うときに中継が新しいチャットを作る。--no-chats で使わない）
python <使う版>/extensions/relay/relay.py probe --side claude   （表示中の会話名と入力欄を見るだけ。送らない）
```

実装済みのコミットを、レビューから始める（`--mode cli` だけ、1ラウンド）：

```
python <使う版>/extensions/relay/relay.py run --mode cli --case <案件ID> --project <作業フォルダー> ^
  --review-from <変更の前のコミット> --report-file <実装の報告（UTF-8）> [--keep-roles] [--max-reviews 4]
```

- 修正と再レビューの往復を、長い会話の中で続けないための入口。呼び出す前に、変更をコミットし、`finish` で編集権を返しておく。新しい会話に送る前に毎回確かめ、誰かが編集権を持っていれば（修正担当が返し忘れたときも）、送らずに止まる。
- レビューの対象は `git diff <コミット>..HEAD` と未コミットの変更。コミットは HEAD より前のものに限る。空のコミットや取り消した変更だけで中身が同じとき、git で確かめられないときは止まる。レビューを送る直前に毎回確かめるので、修正で変更をすべて取り消したときも止まる。指摘があれば、いつもの「修正→レビュー」に続く。
- 修正もレビューも、1通ごとに新しい CLI の会話で頼み、はじめの報告と前回の指摘を添える。相談の提案を断って聞き直すときだけ、同じ会話を続ける（会話IDが返らず、続けられなければ止まる）。直してほしいという返答に指摘の本文がないとき、修正の返答に報告の本文がないとき（印や件数の行だけ）は、次に送らずに止まる。
- レビューだけで終えるなら `--max-reviews 1`（指摘があれば、往復の上限として終了コード1で止まる）。往復・時間・累積文字数の上限、停止、`RUNNING`・`PENDING` は通常の中継と同じ。
- 返答の印は、最後の空でない行だけを見る。その行が正規の印でなければ、前の行に印があっても受け取らずに止まる。
- 画面には、記録の場所、返答の印、指摘の件数、止まった理由（300字まで）だけを出す。返答の全文は `relay\<実行ID>\` にある。件数はレビュー担当が書いた数で、書かれていなければ「不明」。
- 依頼文に書く作業コマンドは、`<データフォルダー>\ai_org.exe`（なければ、中継と同じ版の `hub/ai_org.py`）。通常の中継でも同じ。
- `--keep-roles`：承認されても担当予定（ROLES.json）を入れ替えない。編集権が返っていることは確かめる。通常の中継でも使える。
- Go 版の `ai-org.exe relay run` も同じ指定を受け付けるが、いまは自動運転の予約からしか始められない。

つなぎ方（`--mode`）：

- `app`（既定）：Claude デスクトップアプリ（チャットと Claude Code）と ChatGPT アプリ（OpenAI.Codex の `ChatGPT.exe`。チャットと Codex）の画面に、Windows の UI Automation で書き込み、返答を読む。会話はアプリの履歴に残る。
  - 送るのは、決めた会話（`--claude-code-title`・`--codex-title` など）にだけ。表示されていなければ、中継がアプリのモード（Claude／Code、ChatGPT／Codex）を合わせ、折りたたまれた入れ子のセッションも開いて、サイドバーで同じ題名の項目を1つだけ見つけたときに限って開く（`--no-switch` で開かない）。閉じた会話を開き直す準備はいらない。
  - チャットの会話名を省略すると、中継が「新しいチャット」（Claude アプリは「新規作成」）で会話を作る。題名はアプリが返答の後に付けるので、それまでは送った文の relay-id で会話を見分け、返答が終わったら題名を覚える。
  - 決めた会話が1つに決まらない（同じ題名が2つある）、入力欄が1つに決まらない、入力欄に書きかけの文がある、貼り付けた文を確かめられない、のどれでも送らずに止まる（書きかけの文は消さない）。入力欄の準備待ち・下書きは3秒ごとに再確認する。SetValue後も空欄で利用者の操作がなく、未送信を確認できる場合は3秒後に書き込みをやり直す。手動送信の可能性があれば書き直さず、会話への反映を3秒ごとに待つ。
  - 送るときは入力欄の `ValuePattern.SetValue` と、近くの送信ボタンの `InvokePattern` を使う。書き込み前は同じ空の入力欄を100ミリ秒間隔で2回確認し、入れ替わった場合だけ待ち直す。会話・モード・入力欄の全文を送信直前にも確かめ、送信は1回だけ行う。キー送信・クリップボードは使わない（Enter による予備送信もしない）。ただし、アプリ（Chromium）は書き込みのときに自分の窓を前面に出すので、送る操作は利用者がキーボード・マウスを2秒以上触っていないときに始め、終わったら（失敗しても）利用者の窓を前面に戻す（数秒）。触っている間・画面のロック中は、何もせずに待つ。
  - Claude Code・Codex の返答は、送信後に更新されたローカルの JSONL 記録を2秒ごとに読む。今回の relay-id が先頭付近と末尾付近（それぞれ1024文字以内）の両方にある利用者の文を照合する。貼り付けの包み・短い前置き・ID行末のバックスラッシュを許す。その後の最終返答の印と完了（Claude は `end_turn`、Codex は `task_complete`）の両方を確認すると、画面の安定待ちなしで受け取る。Codex の `phase` がある場合は `final_answer` だけを返答に使い、途中経過は使わない。記録には書き込まない。探索中も発見後も、画面の印だけでは確定しない。30秒間見つからなければ一度だけ理由を表示し、以後は30秒ごとに探し、発見後は2秒ごとに完了を調べる。自動通知では依頼を維持し、通知前の未確定の返答と完了だけを破棄する。最後の空でない行に今回の relay-id 付きの正規の印がある完了返答は、通知や印のない返答が続いても保持し、同じ依頼で再び条件を満たせば最新のものを使う。利用者の新しい発言や対象ターンの中断では確定分も破棄する。別ターンの開始では未確定分だけを破棄し、別ターンの返答で旧依頼の確定分を上書きしない。発見後は対象の記録に行が増えれば道具の実行や途中経過も進みと数える。画面だけが変化しても記録の待ち時間を延ばさない。再送しない。
    - 記録判定の制限（Python・Go 共通）。Claude は origin.kind が human なら利用者を優先し、isMeta・isCompactSummary は自動とする。それ以外は出所なしまたは task-notification で、system-reminder・side-sessions-event・task-notification の完結した塊だけなら自動。通知由来の relay（from・session・current-time 付き）も含む。複数・混在可。Claude の attachment は type が queued_command で attachment.origin.kind が human の場合だけ新しい発言として旧依頼を取り消す。出所不明や他の形式の割り込みは判別できない。
    - Codex は event_msg の task_started と turn_context だけで turn_id を切り替える。別 ID の task_complete・turn_aborted は無視し、遅れて届く item_completed などの ID は使わない。アプリ更新で中断した依頼を再開後の別ターンで完了しても受け取れない。同じターンにも利用者の追加指示があるため、環境情報と AGENTS.md 見出し付き INSTRUCTIONS（パス省略可）だけを自動とし、質問への回答 send_user_message_question_reply はターンを識別できる場合だけ同じ依頼の続きとする。旧形式で ID がなければターン境界は検出できない。
    - どちらも未知の文、閉じ忘れ、塊の間や前後に本文が残る場合は利用者の発言として旧依頼を無効にする。利用者が自動記録と全く同じ形で入力し、出所からも区別できない場合は判別できない。
  - 通常のチャットは2秒ごとに画面を読み、返答と操作欄の境界が確認でき、書き込み中ではなく、印を含む同じ返答が3秒以上続いたら受け取る。送信文が読める場合は末尾の ID なしの印も受け取る。印の後ろに本文が続けば止まる。境界が分からない間は、末尾に今回の ID 付きの印があっても待つ。隠れた窓は画面の文字が更新されないので、前面にせずに1秒だけ表示して促す（チャットは8秒ごと。コードは記録が見つからないときだけ、8秒から倍々に最大300秒）。記録が見つかったコードの行き先は表示し直さない。
  - 記録や境界が確認できず、進みがないまま待ち時間の上限（`--turn-minutes`）に達すると理由を示して止まる。会話と保存結果を確認し、利用者が再開を決めたら `ai-org.exe relay clear-stop --case <案件ID>` で中継の停止を解除する。案件の停止や保留は別に扱う。
  - アプリの画面の作りが変わると読めなくなる。そのときは止まるので、`probe` で確かめる。
  - 中継を動かしている会話（例：この Claude Code の会話）を相手に指定しない。
  - Claude の分割表示（split view）は使えない。分割すると2つの会話が1つの画面（題名はフォーカスのある方）にまとまり、入力欄がどちらの会話のものか決められないので、中継は送らずに止まる。相手の会話は別の窓（ポップアウト）で開く。
- `cli`：Claude Code（デスクトップアプリに同梱の `claude.exe -p`）と Codex（Codex アプリに同梱の `codex.exe exec`）を呼ぶ。それぞれの定額プラン（Claude のサブスクリプション、ChatGPT のプラン）の利用枠を使い、API 料金は使わない。レビュー担当は読み取りだけ（Claude は編集の道具を外し、Codex は read-only の sandbox）。
  - Claude の CLI は、デスクトップアプリのサインインを引き継がない。初めに利用者が一度、`claude.exe auth login --claudeai`（Claude のプランでサインイン）を実行する。
  - 環境変数に API キー（`ANTHROPIC_API_KEY`・`OPENAI_API_KEY` など）があると、CLI はプランではなく API の従量課金で動く（`ANTHROPIC_API_KEY` は claude.exe のサインインより優先される）。中継は CLI を起動するとき、これらの環境変数を子に渡さない。サインインするときも、その端末で `$env:ANTHROPIC_API_KEY = ''` としてから実行する。
  - PATH にある古い単体版の `codex.exe`（0.135.0）は、今のモデル一覧を読めずに失敗する。中継はアプリに同梱の新しい方を使う（環境変数 `AI_ORG_RELAY_CODEX`・`AI_ORG_RELAY_CLAUDE` で指定もできる）。

トークンファイル：Codex は `%TEMP%\ai-org\relay-<実行ID>-codex.token`。Claude は、Claude Code の編集前フックがその会話の一時フォルダー（scratchpad）の `ai-org-<案件ID>.token` だけを見るので、そこに置くよう依頼文で指示する。

限界：

- `app` では、中継は AI の作業の途中で割り込めない（停止の要求は、AI 自身が作業の区切りで `status` を見て止まるのと、中継が次を送らないことで効く）。今すぐ止めるときは、アプリの停止ボタンを押す。`cli` では、待ちの間も数秒ごとに停止を確かめ、止まったら AI のプロセスを終わらせる。
- 「レビュー担当は読み取りだけ」は、`app` では依頼文での指示にすぎない（アプリの会話の権限のまま動く）。`cli` の Claude は編集の道具を外すが、利用者の設定（settings.json）の許可も合わさるので完全な強制ではない。Codex の read-only の sandbox は強制される。push の禁止も依頼文での指示。
- 一方の AI の返答は、もう一方への依頼文に入る（プロンプト注入の経路になる）。返答の終わりの印は、中継が毎回作る予測できない relay-id 付きで、送った文より後ろだけを探すので、転送した文の中の偽の印では進まない。
- コードの隠れた窓の表示し直しは入力フォーカスを移さないが、1秒間ほかの窓を覆う。チャットの返答が読めない場合は、15秒以上の間隔で利用者の操作が2秒以上ないときだけ窓を短く前面にして読み、すぐ元の窓に戻す。操作中はこの更新を見送る。会話の切り替え・ChatGPT アプリのモードの切り替え（後ろの窓ではメニューが開かない）・送信は、アプリが窓を前面に出すので、利用者が触っていないときに限って行い、終わったら利用者の窓に戻す（キーは送らず、前面の窓の入力に一時的に相乗りして戻す）。その数秒の間に打った文字は、相手のアプリに入ることがある（中継は入力時刻と全文の変化を検知すると送信せず止まるが、利用者が Enter を押せばアプリ自身が送信する可能性は残る）。中継先のアプリそのものは、中継の間は操作しない。
- 途中で止まると、実装担当が取った編集権は残る。続けるなら同じ担当で中継を始め直す（AI が start し直す）。やめるなら、その AI に finish を頼むか、基盤の recover で戻す（利用者の確認のうえ）。
- 利用枠の上限に達すると返答が止まり、待ちの上限で中継も止まる。
- `--unattended`（`cli` だけ。自動運転が付ける無人モード）：Claude には MCP（コネクター・プラグイン）を読ませず（`--strict-mcp-config`）、WebFetch・WebSearch を外す。Codex は利用者の `config.toml` と実行規則（rules）を読まない（`--ignore-user-config`・`--ignore-rules`。プラグイン・MCP・danger-full-access を使わない。モデル・推論の強さ・Windows の sandbox の種類だけ引き継ぐ）で、sandbox は workspace-write／read-only・ネットワークなし。環境変数から GitHub などのトークン（`*_TOKEN`・`*_KEY`・`*_SECRET` など。`AI_ORG_*` と Claude のプランのログインは残す）を外し、git の資格情報ヘルパー・SSH・端末での入力を止める。（無人・通常とも）Codex アプリ（親）専用の `CODEX_WINDOWS_REGISTERED_CORE` は単体の codex CLI に渡さない（渡すとコマンド実行だけが「registered Core launch requires an installed app」で失敗する）。事故防止（外から来た文章の指示に乗せられて外へ送る事故）であって、故意の回り道（環境変数を戻す・`--no-verify`・ディスクや資格情報マネージャーに保存された gh・git の資格情報）は防げない。Claude は利用者の設定（許可・フック、MCP 以外のプラグイン）をそのまま読む。`--unattended` を付けない中継は今までどおり。
- `--result-file <パス>`：開始直後に `started`、終わりに終わり方（`done`／`stopped`、種類 `time_limit`・`user_stop`・`usage_limit`・`auth`・`blocked`・`error`、理由、実行ID）を JSON で書く。`time_limit`・`user_stop` は止めた理由の種類（例外の型）で決め、AI や CLI の出力の文言では決めない。

## 自動運転の拡張（extensions/autopilot）

人がいない時間（既定 23:00〜7:00）に、予定（schedule）の案件を relay（`--mode cli`）で1件ずつ最後まで進める。タスクスケジューラーが15分ごとに `tick` を呼ぶ。設計は自動運転の案件の `outputs/DESIGN-autopilot.md`。

- 2つのモード（予定の項目ごとに `--mode`）：`watch`（見守り。利用者の普段の設定のまま）、`unattended`（無人。relay の `--unattended`）、`auto`（時間帯の既定。既定の夜間は無人）。
- 止め方：全体の停止 `stop`（動いている中継にも数秒で届く）と `resume`、案件画面の「一時停止を要求」、`relay.py stop`。
- 勝手に再開しない：中継が正常に終わらなかったら（停止・利用上限・認証切れ・BLOCKED・異常・落ちた）その案件を保留にし、利用者が `release-hold` で解くまで翌日以降も動かさない。時間の上限で止まったときだけ、次の予定で続ける。
- 後片付け：中継が残した `relay\RUNNING` と、その実行の担当名（`<担当> relay <実行ID>`）が持つ編集権だけを、基盤の recover で返す（ほかの編集権には触らない。作業途中の変更は作業フォルダーに残る）。tick ごと落ちた（電源断など）ときは、次の tick が同じ片付けをして案件を保留にする（中継がまだ動いていれば待つ）。
- 上限（`limits.json`、利用者が決める）：1日の回数（既定6）・分（360）・案件ごとの回数（3）、1回の分（60）、1通の待ち（30分）、レビューの往復（3）。回数は中継を始めた回数、分は実際に動いた分で、日をまたいだら開始日に数える。設定が壊れていたら動かない。
- 動かさない条件：保留、中継の停止ファイル、別の中継、案件画面の一時停止、編集権をほかが持っている、作業フォルダーが別の案件に結び付いている、上限。
- 記録：データフォルダーの `autopilot\runs\<日付>.jsonl` と、案件フォルダーの `autopilot.jsonl`。中継の全文は今までどおり `relay\<実行ID>\`。
- 実行の中（環境変数 `AI_ORG_AUTOPILOT_RUN`）からは、保留の解除・予定・上限・再開を変えられない（止めることはできる）。事故防止で、故意の回り道は防げない。
- 中継が自分の上限（`run_minutes`＋15分）を過ぎても終わらなければ、AI のプロセスごと終わらせて保留にする。出力はファイルに書く（孫のプロセスが残っても待ち続けない）。
- タスクは `tick.cmd`（ASCII だけ）から `tick --log` を呼び、結果をデータフォルダーの `autopilot\\tick.log` に追記する。
- Claude のログイン：Claude の CLI はデスクトップアプリのサインインを引き継がず、`auth login` のログインは期限が切れることがある。夜に止まらないよう、定額プランの長期トークン（約1年）を使える。
  1. 端末で `claude.exe setup-token` を実行し、ブラウザーで同意する（初回だけ、利用者の操作）。表示された `sk-ant-oat…` をコピーする。
  2. `python <使う版>/extensions/autopilot/autopilot.py claude-token set` を実行し、貼り付けて Enter（画面には出ない）。
  - 保存先は `~\.ai-org\secrets\claude-oauth.json`（フォルダーは本人と SYSTEM だけ。データフォルダーには置かない）。自動運転は中継を動かすときだけ、環境変数 `CLAUDE_CODE_OAUTH_TOKEN` で Claude に渡す（記録・状態表示・コマンドの引数には出さない）。
  - `claude-token status` で保存日と残り日数（30日を切ると警告）、`doctor` でも確かめる。`doctor --live` は保存したトークンで実際に短く呼び、応答に加えて、読み取り専用の役割で一時フォルダーのランダムな値を読めるか（道具の実行）も確かめる。`claude-token clear` で消す。実行の中（`AI_ORG_AUTOPILOT_RUN`）からは保存・削除できない。
  - 限界：中継の間は AI の環境変数にトークンが入るので、AI がコマンドで読み出すことはできる（無人モードは事故防止まで）。漏れたと思ったら claude.ai でトークンを取り消し、作り直す。
- 実行中はスリープを止める（`SetThreadExecutionState`）。タスクは「利用者がログオン中だけ」（画面のロックは可）・電源接続時だけ・同時実行しない（`schtasks` の既定）。
- 開発版の [承認済み作業の連続実行と停止検知](docs/AUTOPILOT_CONTINUITY.md) は別途設定が必要。

```
python <使う版>/extensions/autopilot/autopilot.py schedule add --case <案件ID> --project <作業フォルダー> [--task "<依頼>"] [--mode auto|watch|unattended]
python <使う版>/extensions/autopilot/autopilot.py status          （停止・保留・今日の回数・予定と動かせない理由・直近の実行）
python <使う版>/extensions/autopilot/autopilot.py tick --dry-run  （今なら何をするか。動かさない）
python <使う版>/extensions/autopilot/autopilot.py stop | resume | release-hold --case <案件ID> --note "<確認した内容>"
python <使う版>/extensions/autopilot/autopilot.py limits show | set --window 23:00-07:00:unattended --max-runs-per-day 6
python <使う版>/extensions/autopilot/autopilot.py doctor [--live]  （CLI・設定・保留・タスクの登録・ふたを閉じたときの電源設定。--live は Claude・Codex を短く呼んでログインを確かめる）
python <使う版>/extensions/autopilot/autopilot.py claude-token set | status | clear   （Claude の長期トークン）
python <使う版>/extensions/autopilot/autopilot.py task-command [--install]  （登録コマンドを表示。--install で登録：利用者の確認後、使う版からだけ）
```

限界：同じ Windows ユーザーで動くので、無人モードは事故防止まで（設計の層1＝専用ユーザーは今後の選択肢）。承認待ち（段階 C）・朝夕の報告・MCP からの操作は第2段階。この PC は Modern Standby なので、ふたを閉じたまま動き続けるかは doctor と試験で確かめる。

## 調査・資料作成（v0.2.5 開発中）

開発用の `run` と別に `research` を使う。ChatGPT が出典付きの初稿を作り、Claude が根拠・比較の抜け・依頼条件をレビューする。指摘は ChatGPT に戻し、修正稿そのものが Claude に承認されたときだけ、案件の `outputs/research-<実行ID>.md` を新規保存する。Git リポジトリや開発担当の交代は不要。

```powershell
python <使う版>/hub/ai_org.py start --case <案件ID> --agent "Codex research <会話名>"
python extensions/relay/relay.py research --case <案件ID> --token-file <表示されたパス> --task "出典付きで比較してください" --chatgpt-title "調査専用" --claude-chat-title "レビュー専用"
```

最初に両アプリで専用の既存チャットを用意し、題名を指定する。接続方式は既定の `--mode app` と、明示選択の `--mode api`（下記）。CLI と新規チャットの自動作成には対応しない。既存の新規チャット作成後に画面が切り替わる問題とは分けて検証する。調査モードはv0.2.5以降で利用できる。

中継が案件の編集権を照合し、チャットにはトークンを渡さず保存を担当する。停止要求・停止ファイル・時間上限・レビュー上限（既定4回、`--max-reviews`）・不正な印・宛先不一致では最終稿を作らない。送受信全文、途中稿、レビュー、停止理由は `relay/<実行ID>/` に残す。編集権を保っている場合に限り、停止後も返答と停止理由の証跡を追記し、実行ロックを片付ける。途中稿や最終稿は既存ファイルを上書きしない。

出典URL・確認日・未確認事項を依頼するが、URLの真正性や出典の閲覧は中継自身では検証しない。Claude の承認は事実の保証ではなく、最終稿を保存するための条件。ブラウズできない場合はその旨を明示するよう依頼する。外部公開・広告申込・申請は行わない。一時停止の要求で止まった場合は、実行担当が `ai_org.py pause-ack --case <案件ID> --token-file <パス>` で停止を報告する。終了後は実行担当が STATUS を更新し、開始時のトークンを使って `ai_org.py finish` で編集権を返す。

アプリ接続の調査は、今回の開始行が見えた状態で未完了を観測した後、生成完了と本文の安定を確認する。Claude通常Chatは今回の識別子を持つ記事の本文領域と状態領域の完了通知、現行の日本語ChatGPTは今回の依頼末尾・話者見出し・返答の「コピーする」操作欄を照合する。停止ボタンがある間は確定しない。終了印で本文を切り捨てず、返答の操作欄直前までを厳密に照合する。未知の表示形式や先頭欠落では、印があっても期限で停止する。Claude通常Chatの入力欄は空段落が読み戻しで減るため、調査モードの送信前照合だけ連続改行の数を吸収する。文字・非空行・行内空白の違いは許可しない。出典URLはチップだけでなく本文に文字として書くよう指定する。

今回の依頼が画面から読めない場合、調査用ChatGPTの専用会話だけ、アイドル時に最新位置へ移動して読み直す。実機では短い比較メモの初稿→承認→全文一致保存、下書き保護、生成中停止を確認済み。任意の長文・表・検索結果を含む表示の一般保証ではなく、対応外のUIでは安全側に停止する。

実モデルレビュー・実機確認の状態は [検証記録](docs/RESEARCH_VERIFICATION.md) を参照。

### APIを明示的に選ぶとき

通常はアプリ接続のまま。環境変数にAPIキーがあっても、API接続を自動で使わない。`--mode api` を指定した場合だけ作成側とレビュー側をAPIへ接続する。アプリの不調・利用上限・キー未設定を理由に、自動でAPIへ切り替える処理はない。開発用の `run` と既存CLIのキー除外も変えない。

利用できるプロバイダーは `gemini` と `anthropic`。作成側・レビュー側の両方についてプロバイダーとモデルIDを明示する。API側の名前がログに出るので、Geminiを使った結果をChatGPTの結果とは表示しない。

```powershell
python extensions/relay/relay.py research --mode api --case <案件ID> --token-file <開始時のパス> --task-file <依頼ファイル> --author-provider gemini --author-model gemini-3.5-flash-lite --reviewer-provider anthropic --reviewer-model claude-haiku-4-5-20251001 --api-max-calls 8 --api-max-output-tokens 4096
```

キーは既存のユーザー環境変数から読む。キーの値をコマンド・依頼文・ファイルに書かない。

| プロバイダー | 既定の環境変数 | 別キーの明示選択 |
| --- | --- | --- |
| `anthropic` | `ANTHROPIC_API_KEY` | なし |
| `gemini` | `GEMINI_API_KEY` | `--author-key-env JIN_STRATEGY_GEMINI_API_KEY` または `--reviewer-key-env JIN_STRATEGY_GEMINI_API_KEY` |

Geminiの別キーへ自動で切り替えない。`--*-key-env` に渡すのは変数名であり、キーの値ではない。API用の引数だけを付けて `--mode api` を忘れた場合は、送らずに止まる。

APIは従量課金。作成側とレビュー側の合計で既定8回（最大20回）、1回あたり既定4096出力トークン（最大8192）、固定のシステム指示を含め既定50000入力文字に制限する。`--api-max-calls`・`--api-max-output-tokens`・`--api-max-input-chars` で変更できる。これは金額の上限ではない。失敗・応答不明も試行上限に数え、自動再送しない。送信後に停止した場合、すでに送られた要求の処理や課金をプロバイダー側で取り消せる保証はない。

1回の待ち時間はアプリと同じ `--turn-minutes`（既定60分）で指定する。全体の `--max-minutes` と停止要求も待機中に確認する。90秒の固定打ち切りはしない。長い出力や思考モデルでは余裕を持った待ち時間を設定する。Geminiの思考トークンも出力枠を使うため、上限内で本文が完結しなければ停止する。

APIを選ぶと、案件の目的・完成の目安・依頼文・生成稿とレビューが選択した外部API事業者へ送られる。依頼に含める資料も送信対象になる。

記録には接続先、モデル、上限、環境変数名、試行回数、終了理由、APIから返されたトークン数を残す。キーの値やHTTPエラーの生本文は記録しない。トークン不足、拒否、ツール要求、応答形式不正では完成稿として扱わず停止する。承認済み最終稿だけを保存する条件はアプリ接続と同じ。

API接続はテキスト生成のみ。アプリのブラウザー・ローカルファイル・検索機能を引き継がない。参照資料を依頼に含め、実際に閲覧していないURLは確認済みとしない。モデルIDは利用するキーで使用可能なものを指定する。一覧に表示されても、生成要求で404になるモデルがあることを今回の実接続で確認した。

## 自動テスト

```bash
python tools/check.py
```
