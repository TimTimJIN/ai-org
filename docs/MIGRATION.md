# app-relay からの移行記録

## 段階1：リポジトリ化（2026-11-18）

- 取り込み元：`Documents\ChatGPT\AI駆動×AI駆動\app-relay`。移行前の控え：`AI駆動×AI駆動\app-relay_控え_20261118.zip`（SHA-256 `bf8d320ed6c875d30cdf7e037c2040704903db43077bd06a9fbc3fa79f8091e8`、ファイル107件）。
- 最初のコミット（bd9a991）で、コード（`*.py`、`uia.ps1`、`*.cmd`）を `hub/` に、文書（`*.md`）を `docs/` に、内容を変えずに置いた。データ（cases、inbox、data、knowledge-vault、work-test）とショートカット（`.lnk`）、`__pycache__` は取り込んでいない。
- コードとデータの分離：データの置き場所を `hub/data_root.py` に集め、環境変数 `AI_ORG_DATA` で指定するようにした。変更したのは `workspace_hub.py`（案件フォルダーの既定値）、`app.py`（ChatRelay のデータ）、`seed_knowledge.py`、`verify_work.py`、`knowledge.py`（`--store` の既定値。レビュー対応で追加）。
- 旧コマンドの中継：`legacy/forward.py` を追加。
- 注記：「内容を変えずに」は改行コードを除く。`docs/KNOWLEDGE.md` は CRLF が `.gitattributes` で LF に、`*.cmd`・`uia.ps1` は取り出すと CRLF になる。

### レビューへの対応（Claude 独立レビュー b38299fe…、重大指摘なし）

- 中継スクリプトを import すると止まるようにした（旧テストや unittest から誤って CLI が動かないように）。
- 使う版の場所は `ai-org-home.txt` を優先し、相対パスは中継スクリプトのフォルダー基準で解決し、環境変数を展開する。データの置き場所は常に中継スクリプトのフォルダー（環境変数 AI_ORG_DATA より優先）。
- AI_ORG_DATA は、絶対パスで、中に cases があるフォルダーだけを受け付ける（綴りの誤りなどで新しい案件記録を作らない）。
- `knowledge.py` の `--store` の既定値をデータフォルダー基準にした。使われていない `workspace_hub.ROOT` を削除。

### 再確認への対応（7ec1024e…、重大指摘なし）

- 戻し方をコードだけに限定した（下の手順）。`seed_knowledge.py` に `__main__` の判定を入れた。使う版は開発用のクローンに依存しないよう、worktree ではなく独立した clone にした。

## 本番切り替えの手順

1. テストとレビューを通した版にタグ（例：`v0.1.0`）を付け、`git clone --branch v0.1.0 <リポジトリ> %LOCALAPPDATA%\ai-org\v0.1.0` で使う版を取り出す。開発用のクローンとは独立しているので、開発用を動かしても消しても影響しない。
2. 置き換えと削除の前に、手順3・4の対象ファイルだけを `AI駆動×AI駆動\app-relay_旧コード_<日付>\` に写して残す（データは含めない）。
3. データフォルダー（app-relay）に `ai-org-home.txt` を置き、使う版のフォルダーを絶対パスで書く。次のファイルを `legacy/forward.py` の写しに置き換える：`workspace_hub.py`、`hub_ui.py`、`app.py`、`knowledge.py`、`verify_work.py`、`seed_knowledge.py`。v0.2.0 以降は `ai_org.py` も置く。
4. 次のファイルはデータフォルダーから消す（使う版の hub/ にある）：`case_editing.py`、`case_guide.py`、`core.py`、`native.py`、`uia.ps1`、`test_*.py`、`__pycache__`。
5. 次は残す：`open_hub.cmd`、`start.cmd`（中継経由で動く）、`*.md`（案件向けの AGENTS.md が `app-relay/WORKSPACE_HUB.md` を参照しているため）、ショートカット（`.lnk`）、データ（cases、inbox、data、knowledge-vault、work-test）。
6. 写しで確認済みの項目に加え、本番で旧コマンドと案件画面を確認する。
7. 戻すとき：手順2で残した旧コードを app-relay に写し戻し、`ai-org-home.txt` を消す。**データ（cases、inbox など）は戻さない**（切り替え後の claim、コメント、review-note などを失わないため）。控えの zip は、データまで含めて失ったときだけ使う。
8. 版を上げるとき：新しいタグを別のフォルダーに clone し、`ai-org-home.txt` をそのフォルダーに書き換える。前の版のフォルダーは、戻すために残しておく。

### 確認したこと

- 取り込み前の app-relay で自動テスト63件が成功。リポジトリでは、追加した5件を含む68件が成功し、テスト後に `hub/` にデータのフォルダーが作られないことを確認。
- 本番データの写し（一時フォルダー）に中継スクリプトを置き、次を確認した。本番のデータには触れていない。
  - 案件フォルダーから旧コマンド `python ../../workspace_hub.py work-state` が動く。
  - claim・release が写しの側にだけ記録される。
  - データフォルダーから draft-status、verify_work が動く。
  - 中継経由で案件画面（hub_ui）が起動し、5秒後もエラーなく動いている（画面の操作は未確認）。

### 本番切り替えの実施（2026-11-18、ユーザーの指示「pushと本番の切替含め、残タスクを進めて」）

- GitHub（TimTimJIN/ai-org）に main と タグ v0.1.0（44d58e9）を push。使う版を `%LOCALAPPDATA%\ai-org\v0.1.0` に clone。
- 旧コード19件を `AI駆動×AI駆動\app-relay_旧コード_20261118\` に写し、ハッシュの一致を確かめてから、手順3・4のとおり置き換えと削除をした。`ai-org-home.txt` は使う版の絶対パス。
- 切り替え後に確認したこと：スワイプと ai-org の両案件フォルダーから旧コマンドの work-state、データフォルダーから draft-status と verify_work、引数の誤りで終了コード 2、`open_hub.cmd` から案件画面が起動、データフォルダーに `__pycache__` ができない。
- 未確認：案件画面での操作（案件の表示、claim、保存）。利用者が画面を使ったときに確かめる。

## 段階2：作業コマンドと開発向けの拡張（v0.2.0、2026-11-18）

- 中核の作業コマンド（hub/ai_org.py、session.py）と開発向けの拡張（extensions/dev）を追加。段階3の準備（必須化の方針、register）も含む。
- Claude 独立レビュー：bd771276…（重大1・中6・軽微4）→ d6d72a2f…（重大なし、中2・軽微5）→ 71f23403…（重大なし、中2・軽微2）→ b248d850…（重大・中なし、軽微3）。各指摘に対応した。最後の軽微3件は v0.2.1 で対応する（Claude Code の編集前フックが git の設定 ai-org.case も見る、手で結び付けたリポジトリに git の設定を補う、コミット1回で確認が2回動く）。
- 切り替え：v0.2.0（14effdf）を `%LOCALAPPDATA%\ai-org\v0.2.0` に clone し、その場でテスト101件が成功。データフォルダーの `ai-org-home.txt` を v0.2.0 に向け、中継に `ai_org.py` を加え、ほかの中継も v0.2.0 の forward.py に更新した。前の版 v0.1.0 のフォルダーは戻すために残している。
- 切り替え後の確認：旧コマンド（work-state、draft-status）、中継経由の `ai_org.py status`・`guard`、案件画面の起動、データフォルダーに `__pycache__` ができないこと。

## 段階3・4：必須化とスワイプ案件の切り替え（2026-11-18、利用者が4項目すべてを承認）

- 利用者の設定 `%USERPROFILE%\.ai-org\config.json`：dev_roots＝`Documents\2_programing\git`、exclude なし、data＝app-relay、home＝v0.2.0。既存の4リポジトリは除外せず、使うときに案件登録する。
- git の共通設定：`core.hooksPath` を `%LOCALAPPDATA%\ai-org\v0.2.0\extensions\dev\githooks` に（以前は未設定）。
- Claude Code のユーザー設定 `~/.claude/settings.json`：PreToolUse（Edit／Write／NotebookEdit）に `python <v0.2.0>/extensions/dev/dev.py claude-guard`、`onFailure: block`。既存の `agentPushNotifEnabled` は残した。`~/.claude/CLAUDE.md` に共通指示を新規作成。
- Codex の共通指示 `~/.codex/AGENTS.md` を新規作成。
- 安定したパスとして `%LOCALAPPDATA%\ai-org\current`（ジャンクション）を試したが、この環境ではジャンクションを通したファイルを Python・cmd から開けなかった。そのため使わず、各設定に版のフォルダーを直接書く。
- 動作確認：開発フォルダーに一時的な未登録リポジトリを作り、Claude Code の Write と git commit がどちらも止まることを確かめてから消した。ai-org とスワイプのリポジトリでは、編集権を持つ会話のコミットが通ることを確かめた。
- スワイプ案件（段階4）：`dev.py register` で `.ai-org.json` と git の設定を書き、リポジトリ単位の `core.hooksPath`（.githooks）を外し、手元専用の試作フックを消した。スワイプ案件に置いていたカイゼンの試作・レビューの記録は、ai-org 案件の `history/kaizen-from-swipe-20261118` に移した（ハッシュ一致を確認）。

## v0.2.1（2026-11-18）

- 内容：v0.2.0 最終レビューの軽微3件（編集前フックも git の設定で結び付けを判定、手で置いた結び付けを編集権の確認後に git の設定へ補う、確認が2回動くのは意図）、`report` コマンド。
- Codex レビュー（codex exec、ChatGPT アカウント、読み取り専用。記録は Claude Code が代行）：c87fd7a2…（重大3）→ 33b1bea3…（重大1・中1、前回の5件解消）→ 0026c2f8…（前回の新指摘は解消。残る2件は限界として扱った：report は既定で自由記述を載せない形にし、fast-forward のマージはコミットを作らないため git のフックでは止められないと README に記載）。
- 切り替え：v0.2.1（58664db）をローカルのリポジトリから `%LOCALAPPDATA%\ai-org\v0.2.1` に clone（GitHub への push は Claude Code の自動判定で止められたため、利用者に依頼）。テスト112件成功。6か所の設定と中継を v0.2.1 に更新。未登録の一時リポジトリで、Claude Code の Write と git commit が止まることを確認してから消した。

- 2026-11-18 復旧：既存のインストール先が欠落していたため、同じタグ `v0.2.1`（`58664db`）を同じパスに再配置した。設定の参照先はそのまま使い、復旧版で hub 85件と dev 27件のテストが通過した。

## v0.2.2（2026-11-20、利用者の指示「使う版も上げて」）

- 内容：UI/UX 指針 `docs/DESIGN.md`（83fc9ce）、案件画面の改善（6798014：次の操作だけを主ボタンに、一覧と見出しに案件の状態、選択色・枠線の色）。Claude 独立レビュー（指針：重大1・中5・軽微2、画面：中2・軽微5）を反映し、再確認で新しい重大・中なし。
- 切り替え：タグ v0.2.2（6798014）をローカルのリポジトリから `%LOCALAPPDATA%\ai-org\v0.2.2` に clone し、その場でテスト117件（hub 90、dev 27）が成功。上の手順2のうち5か所を v0.2.2 に書き換えた（`~/.codex/AGENTS.md` には版のパスがないため変更なし）。中継の `legacy/forward.py` は v0.2.1 と同じなので置き直していない。書き換え前の5か所の写しは会話の一時フォルダーに取った（戻すときは手順4）。
- 切り替え後の確認：設定の JSON の読み込み、中継経由の `ai_org.py status` と旧コマンド `work-state`、中継経由で実データの案件画面が新しい表示で起動、未登録の一時リポジトリで git commit と Claude Code の Write が止まる（確認後に消した）。
- 気づいた点：実データでは、長い案件名が一覧の列幅で途中から切れる（DESIGN.md の診断に追加）。
- 未実施：タグ v0.2.2 と本記録のコミットの GitHub への push（利用者の承認待ち）。

## v0.2.3（2026-11-30、利用者の指示「使えるようにして、あると良いこともすべて進めて」）

- 内容：担当予定の「交互」（82f27cb、--turn-done で番を終えたときだけ入れ替え 13ab1e4）、Claude と Codex の対話中継 `extensions/relay`（ac6e1c1、1ラウンド2往復 3b59f38、CLI に API キーを渡さない）。中継はアプリの画面を通した往復を、使い捨ての案件で両方向とも実機確認した。Claude 独立レビュー：重大1（偽の承認の印）を直し、再確認で解消。
- 切り替え：タグ v0.2.3 をローカルのリポジトリから `%LOCALAPPDATA%\ai-org\v0.2.3` に clone し、その場でテスト144件（hub 100、dev 27、relay 17）が成功。下の手順2の6か所のうち、版のパスを含む5か所（(1)〜(5)）を v0.2.3 に書き換えた。中継の `legacy/forward.py` は v0.2.2 から変わっていないので置き直していない。書き換え前の写しは会話の一時フォルダーに取った（戻すときは手順4）。
- (6) Codex の共通指示 `~/.codex/AGENTS.md`：段階3で作成と記録していたが、実際には空（0バイト、2026-04-09 更新）だったので、Claude Code 側と同じ手順（Codex 向けに、担当名を「Codex」で始める、トークンファイルの場所、編集前のフックがないこと、--turn-done、自動中継の扱い）で書いた。`codex exec`（読み取りのみ）で、Codex がこの指示を読むことを確かめた。
- `~/.claude/CLAUDE.md` に同じ2行（--turn-done、自動中継の扱い）を足すのは、Claude Code の自動判定（自分の指示を書き換える操作）で止められたため、利用者に依頼した。
- Claude の CLI：利用者の環境変数（ユーザー）に `ANTHROPIC_API_KEY` があり、利用者の端末から起動した claude.exe は API キー（従量課金）で動く状態だった。中継の CLI はこれらの API キーを子に渡さないようにし、利用者が `claude.exe auth login --claudeai`（プランでのサインイン）を行う。
- 切り替え後の確認：設定の JSON の読み込み、中継経由の `ai_org.py status`・`finish --help`（v0.2.3 の --turn-done が出る）・旧コマンド `work-state`、未登録の一時リポジトリで git commit と Claude Code の Write が止まる（確認後に消した）。
- **重大な発見：使う版のフォルダーが、実際には Claude アプリの中にしかなかった。** Claude デスクトップアプリは Windows のパッケージアプリなので、その中で動く Claude Code が `%LOCALAPPDATA%` に書いたものは、アプリ専用の場所（`%LOCALAPPDATA%\Packages\Claude_pzs8sxrjxfjjc\LocalCache\Local\ai-org`）に振り替えられる。v0.2.1・v0.2.2 の clone も同じで、利用者の端末や Codex からは `%LOCALAPPDATA%\ai-org` そのものが存在しなかった。そのため Claude アプリの外では、git の共通フック（core.hooksPath の先がない）が黙って働かず、データフォルダーの中継（ai_org.py など）も使う版を見つけられなかった。11-18 の「インストール先の欠落」もこれが原因と考えられる。
  - 対処：利用者の端末（Claude アプリの外）から v0.2.3 と v0.2.2 を `%LOCALAPPDATA%\ai-org` に clone し直した（設定のパスは変えない）。端末から：テスト144件成功、中継経由の status と --turn-done、未登録リポジトリの commit が止まる、を確かめた。Codex（codex exec、読み取りのみ）からも中継経由の status が動いた。
  - Claude アプリの中から見ると、アプリ専用の場所の写し（同じ edafdf8）が優先される。中身は同じなので、そのまま残した。
  - 今後：版を上げるときの clone とテストは、Claude アプリの中ではなく利用者の端末（Claude Code なら Terminal パネルへの run_in_terminal）で行う（下の手順1）。

## v0.2.4（2026-12-01、利用者の依頼「claude、claude code、chatgpt、codexでリレーする仕組みはつくれます？場合に応じてai-org側が次どこでチャットすべきか判断もしてほしい」）

- 内容：中継の行き先を4つ（Claude のチャット、Claude Code、ChatGPT のチャット、Codex）に広げ、次の行き先を規則（`extensions/relay/router.py`）で決める（6cc7250）。AI の提案（相談・計画のやり直し）は上限の中で通す。閉じた会話は中継がアプリのモードを合わせて開き直し、チャットは会話名がなければ中継が作る。
- 確認：使い捨ての案件で、両方向（Claude Code 実装・ChatGPT 計画・Codex レビュー／Codex 実装・Claude 計画・Claude Code レビュー）を実機で確認。自動テスト156件（hub 100、dev 27、relay 29）。Claude 独立レビューの major4件・minor3件を反映（残る minor1件は送らずに止まるので限界として残す）。
- 使う版の切り替え（下の手順1〜3）は、まだ行っていない（使う版は v0.2.3 のまま）。中核（hub/）と legacy/forward.py は v0.2.3 から変わっていないので、中継を使わないなら切り替えなくても影響はない。

### 版を上げるとき

1. 新しいタグを `%LOCALAPPDATA%\ai-org\<版>` に clone し、その場で `python tools/check.py` を通す。**Claude アプリの中からは行わない**（書いた先がアプリ専用の場所に振り替えられ、Codex や端末から見えない）。利用者の端末で行い、端末から `Test-Path` で実体があることを確かめる。
2. 次の6か所の版のフォルダーを書き換える：(1) データフォルダーの `ai-org-home.txt`、(2) `%USERPROFILE%\.ai-org\config.json` の home、(3) git の共通設定 `core.hooksPath`、(4) `~/.claude/settings.json` のフックの args、(5) `~/.claude/CLAUDE.md` のパス、(6) `~/.codex/AGENTS.md` のパス。
3. 中継（データフォルダーの `*.py`）を新しい版の `legacy/forward.py` で更新する。
4. 戻すときは、2 の6か所を前の版に戻し、3 の中継も前の版の `legacy/forward.py` で置き直す。前の版のフォルダーは残しておく。

### レビュー（段階1）

- Claude 独立レビュー（Claude Code サブエージェント）：b38299fe…（重大指摘なし）、再確認 7ec1024e…（重大指摘なし）。
- Gemini の実モデルレビュー：2026-11-18、ユーザーの判断で当面なし。


## v0.2.5の配布（2026-12-11）

利用者がコミット・正式タグ・push・普段使う版の切り替えを明示承認。リリース対象はresearch（調査・資料作成）とAPIの明示選択。通常app、APIは--mode apiと両provider/modelを指定した場合だけ環境キーを使う。自動API切替は行わない。

配布前に全225件（hub100/dev27/relay98）、両アプリの実モデルレビュー、最小ネイティブ実機確認（正常系・下書き保護・生成中停止）を完了。実機の条件と制約はRESEARCH_VERIFICATION.md。

上記「版を上げるとき」に従い、mainをコミットして正式タグv0.2.5を付け、mainとタグをpushする。%LOCALAPPDATA%\ai-org\v0.2.5へ独立cloneし、そのコピーでもtools/check.pyを通してから6か所の参照とデータフォルダーの中継を更新する。変更前の設定は案件outputs外のバックアップへ保存し、旧v0.2.3も保持する。設定のJSONを読み直し、参照先・旧コマンド・新researchのhelp・編集権ガードを確認する。バックアップに利用者設定が含まれ得るため、内容をGitやレビュー用資料へ転記しない。

実際の配布commit/tag/pushと切り替え結果・戻す場所は、開発案件のSTATUS.mdとoutputs/v025-release.jsonへ記録する。

## v0.3.0-rc.6 への切り替え（2026-12-17、利用者の承認「切り替えて」）

- 内容：Claude の長期トークン（`claude setup-token`）の保存と、自動運転の夜の作業のときだけの受け渡し（`autopilot.py claude-token set|status|clear`）。relay は Codex 側からこの変数を外す。Claude・Gemini の実モデルレビュー（どちらも対応後に重大・中なし）。
- 配置：タグ v0.3.0-rc.6（1eef13f）を端末で `%LOCALAPPDATA%\ai-org\v0.3.0-rc.6` に clone し、`tools/check.py` が全件成功（hub 104・dev 27・relay 105・autopilot 41・MCP 50）。GitHub への push はまだ。
- 切り替え（端末で基盤の案件の `outputs/rc6-switch.ps1`。`-DeployOnly` で配置と検証だけもできる）：6か所を rc.5 から rc.6 に書き換え。変更前の写しは `%LOCALAPPDATA%\ai-org\backups\before-rc6-20261217-134845`。MCP サーバーを rc.6 で起動し直した（`/health` 200）。
- 切り替え後の確認：設定に rc.5 の参照が残っていない、`ai_org.py status`、rc.6 の `claude-token status`（未保存）と `doctor`（未登録のタスク以外は OK）。
- 戻すとき：控えの5ファイルを戻し、`core.hooksPath` を rc.5 の githooks に戻し、MCP サーバーを rc.5 の server.py で起動し直す。
- 未実施：トークンの保存（利用者が `claude setup-token` の後に `claude-token set`）、タスクスケジューラーへの登録、試験案件での夜間の実走。

## v0.3.0-rc.5 への切り替え（2026-12-17、利用者の承認「切り替えて」）

- 内容：自動運転の第1段階（extensions/autopilot）と relay の無人モード（`--unattended`・`--result-file`）。Claude・Gemini の実モデルレビュー（どちらも対応後の再確認で重大・中なし）。
- 配置：タグ v0.3.0-rc.5（26d9058、注釈付き）をローカルのリポジトリから利用者の端末（Claude アプリの外）で `%LOCALAPPDATA%\ai-org\v0.3.0-rc.5` に clone し、その場で `tools/check.py` が全件成功（hub 104・dev 27・relay 104・autopilot 35・MCP 50）。GitHub への push はまだ。
- 切り替え（端末で基盤の案件の `outputs/rc5-switch.ps1`）：6か所を v0.3.0-rc.4 から v0.3.0-rc.5 に書き換え（文言の変更なし）。変更前の写しは `%LOCALAPPDATA%\ai-org\backups\before-rc5-20261217-122615`。MCP サーバーを rc.5 の server.py で起動し直した（`/health` 200、トンネルはそのまま）。
- 切り替え後の確認：設定に rc.4 の参照が残っていない、中継経由の `ai_org.py status`、rc.5 の `autopilot.py status`・`task-command`（使う版からの実行と判定）。
- 戻すとき：控えの5ファイルを元の場所に戻し、`core.hooksPath` を rc.4 の githooks に戻し、MCP サーバーを rc.4 の server.py で起動し直す。rc.4 のフォルダーは残している。
- 未実施：タスクスケジューラーへの登録（`task-command --install`）、Claude の CLI のログインし直し、試験案件での夜間の実走。

## v0.3.0-rc.4 への切り替え（2026-12-16、利用者の承認「切り替えて」）

- 内容：AI からの案件確定（`workspace_hub.py confirm-draft`、MCP の `confirm_case`）。利用者の方針「ai-org は主に Claude・ChatGPT から操作し、画面は主に一時停止に使う」による。Gemini 実モデルレビュー（重大2・中3・軽微1 → 対応後の再確認で重大・中なし）。
- 配置：タグ v0.3.0-rc.4（33613a4）をローカルのリポジトリから利用者の端末（Claude アプリの外）で `%LOCALAPPDATA%\ai-org\v0.3.0-rc.4` に clone し、その場で `tools/check.py` が全件成功（hub 104・dev 27・relay 98・MCP 50）。後に main（1b3ac77）とタグを GitHub に push した（利用者の承認「push して」）。
- 切り替え（端末で `outputs/rc4-switch.ps1` を実行）：上の6か所を v0.2.5 から v0.3.0-rc.4 に書き換え。中継（legacy/forward.py）は v0.2.5 から変わっていないので置き直していない。`~/.claude/CLAUDE.md` と `~/.codex/AGENTS.md` の「利用者が案件画面で確定してから start」を「AI が confirm-draft で確定してから start（ChatGPT などは MCP の confirm_case）」に変更。変更前の写しは `%LOCALAPPDATA%\ai-org\backups\before-rc4-20261216-201644`。
- MCP サーバーを rc.3 から rc.4 の server.py で起動し直した（同じ専用環境・設定。トンネルはそのまま）。`/health` が 200。
- 切り替え後の確認：設定の JSON の読み込み、中継経由の `ai_org.py status` と `workspace_hub.py confirm-draft --help`、未登録の一時リポジトリでの git commit が止まる（確認後に消した）。実際に「AI社長の自動運転」の下書きを confirm-draft で確定できた。
- 戻すとき：控えの5ファイルを元の場所に戻し、`core.hooksPath` を v0.2.5 の githooks に戻し、MCP サーバーを rc.3 の server.py で起動し直す。v0.2.5・rc.3 のフォルダーは残している。
- 残り：git フックの中止メッセージがまだ「利用者が案件画面で確定し」と案内している（dev.py の文言）。ChatGPT からの `confirm_case` の実呼び出しは未確認。
