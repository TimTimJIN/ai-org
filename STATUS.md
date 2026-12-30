# ai-org 開発状況

更新: 2026-12-30 18:24（日次集計の予約タスクを登録、Claude Code ai-org fdcc43bb。候補 919dc8c は全体検証とClaude・Geminiのレビューで承認）

12/30 16:48 の候補 0aa7795（HEAD 87ab025）の全体検証は日次集計が合格し、次の2件だけ失敗。数字だけの012345678901で TestApproveOne が正しい承認を消費し、履歴を旧版→新版の順に作ると TestRecoverCommand がタグ確認前に v1.0.1 を要求することを再現した。試験用の数字だけのコードとDBの先頭をAにそろえて小文字拒否を確認し、復旧履歴は新版→旧版に固定。製品変更なし。
追加調査で cmd/ai-org の終了試験も準備と確認の間に日付が変わると失敗するため、一時STATUSに当日と翌日を用意。古い日付の拒否を維持し年越しを検査。TestConsole は数字だけだと小文字変換を検証できないが、失敗原因ではないので未変更。
確認：指定2件は単独各30回合格、修正後の数字固定も合格。mcp・promote はパッケージ合格。TestSessions、TestDevLifecycle（StableFinish含む）、TestFixtureRollover は合格。cmd/ai-org 全体は10件失敗し、87ab025 の試験を重ねた実行でも同じ10件が失敗（taskkill のアクセス拒否、no_candidate 等）。TestAutopilotDryRun、TestDevBranch、TestTurnsTogether、TestRecoverKilled、TestSimulateTick、TestUsageGate、TestRelayProgram、TestTickLog、TestRelayTurn、TestTickLogContinues。全体検証の再実行は未実施。
2026-12-30 18:24 追記：919dc8c は全体検証合格（934件）、Claude は承認（重大0・軽微6、中継 c818）、Gemini も承認。利用者の承認で予約タスク「ai-org daily summary」（毎日 00:20）を登録し、初回を実行。12/26〜12/29 の4日分が report と一致し、Notion に写した。次は③ Codex の台帳の記録。

更新: 2026-12-30 16:46（定期実行② 日次集計、実装 Codex relay b03f、コミットと検証 Claude Code ai-org fdcc43bb。候補 0aa7795、レビュー待ち）

候補は 0aa7795f748817343a722b09800597a6ae3dd141。前の候補 0a0ae67 への Claude の指摘（重大1・軽微7）に対応。
候補 0a0ae67 の全体検証は合格（934件、スキップ29、HEAD be6dcaa）。Claude Code 2回目は要修正（重大1・軽微7）。以下は未コミットの修正。Claude Code のレビュー待ち（中継 20261230-163507-b03f）。
sessions を必須化。下位の一覧失敗は消失を除き、系統別件数・確認分・読取不能とトークン不明を保存。固定直前の欠落も保持。Damaged に元の照合印を保持し、対象の終了延長と別予定の書きかけを処理。両一覧の標準エラーに直近の固定・不正行・一覧失敗・前日から0回の注意。投稿中断時の版控えと再照合を README に明記。
5146c5f→be6dcaa の停止から継続への変更を再点検。走査・必須ルートは上記。会話の stat・非通常ファイル・開く／読む・再stat・読込中の置換・短縮・複製競合は対象の読取不能、既知の対象外は区間保持。台帳行は不正件数と照合不能、履歴短縮・差替は系統別固定と注意。設定・必須履歴の読取失敗は停止、利用記録の飛ばしは読取不能・トークン不明。
指定 Go の cmd/schedcheck のみ。旧版に走査差替口だけを加えた overlay で追加10例失敗、修正後合格（8.958秒）。実記録12/26〜29を一時先に2回集計（896件、再読1件）、最終版でも同じ一時先で2回（再読1件、0件）。全回4日同版、各日・各AIの回数、作業、待機、停止、不明、トークン4区分が report と一致（Claude Code 452回、Codex 76回）。一覧失敗・ログと台帳の不正行0。
今回分の全体検証・再レビュー・長期運転・将来の形式は未確認。同サイズ同更新日時の置換、圧縮前の未読追記は検出に限界。次は所有者側でコミット・全体検証・再レビュー。本番変更・外部送信なし。

更新: 2026-12-30 16:00（定期実行② 日次集計、実装 Codex relay 0c7b・f3c3、コミットと検証 Claude Code ai-org fdcc43bb。候補 64d9862、レビュー待ち）

候補は 64d9862dc8983087c74de4c748f1ddc8cba7b0aa。Python 側の変更はなく照合値はそのまま。70%の決まりの例外（利用者承認 12/30）で②・③を進める。タスクの登録は未実施で、レビュー後に確認する。
schedcheck に daily・pending・markdown・posted を追加。report の集計を予定別に再利用。遅着時は投稿済みの日を訂正扱いにして再掲しない。Notion の同日確認・追記・印と予約案は README に記載。
確認：go test -count=1 ./cmd/schedcheck 合格。日付境界、停止後の補完、変化なし、読取不能、排他、保存中断、投稿後の変更、圧縮と時計逆行を確認。実記録12/26〜29を一時先で集計。初回918ファイル41.13秒、変更なし0ファイル0.42秒。
追補：削除済み会話を保持し、移動・圧縮を同一名で照合。空の入力元・台帳やログ等の短縮と差し替えは保存前に停止。追記中は読取不能を明示し再読。ログ不正行は日別と日付不明に分離。遅着を1週間待ち、8日前以前の保存済み集計を固定。corrections・corrected と -new-period を追加。
再確認：追加11例が修正前に失敗。追記試験を確定的にして go test -count=1 ./cmd/schedcheck 合格（7.335秒）。実記録12/26〜29を一時先で2回集計、919ファイル43.81秒、同名照合5ファイル0.55秒。4日とも版・回数一致。サイズと更新日時が同じ会話の置換は検出対象外。
次：Claude Code のレビュー待ち（中継 20261230-155143-f3c3）。HEAD 732dad6、未コミット。外部送信・本番変更なし。

更新: 2026-12-30 15:25（使用版を v0.3.0-rc.24 に切り替え、Claude Code ai-org fdcc43bb）

使用版を v0.3.0-rc.22 から v0.3.0-rc.24（6b50360d7e5f148714e53f0b2e4df283dd4e6dba）へ切り替えた。候補の全体検証は合格（930件、スキップ29）、Claude は承認（重大0・軽微1）。
例外（利用者承認）：Gemini は承認していない。最後の判定は 106de60 への要修正で、6b50360 は見ていない。画面 on の検査を通すため、マニフェストの Gemini に true と記入した。残る指摘は、実際の停電・実AIでの動作・自動で入る文の将来の形が未検証。画面を使う中継の実機確認も後に回し、確かめるまで使わない。
予約タスク ai-org autopilot と tick.cmd は tools\autopilot-6b50360 の ai-orgw.exe・ai-org.exe に変更。隔離試験12件合格。参照・履歴（activated）・保留4件・予定・旧版の保存・ロックなしを照合し一致。
自動運転（autopilot/STOP）と Claude lead（STOP）は停止、予約タスク2件は無効のまま。再開は、実AIで最初の1件を確かめる手順（plan.md の5・6）と別の承認の後。記録は案件の outputs/release-prep/exception-rc24.md と switch-rc24。push はしていない。

更新: 2026-12-30 15:08（実装 Codex relay c92f、コミットと検証 Claude Code ai-org fdcc43bb。候補 6b50360、レビュー待ち）

新しい候補は 6b50360d7e5f148714e53f0b2e4df283dd4e6dba（修正本体は ad9cbd7）。Python の全試験に合格し照合値を更新。
候補 106de60（修正本体 733afb1、HEAD ae971bc）は全体検証合格（930件、スキップ29）。Claude は要修正（重大1・軽微4）。Gemini も要修正（コード指摘なし、停電・実AI・将来の記録形式が未検証）。
重大1と軽微1〜4を修正。Python・Go ともターン開始だけで ID 更新、別 ID の終了・中断を無視。次ターン開始後も確定分を保ち、新しい発言（Claude の human queued_command を含む）で破棄。Go の印判定を ID 必須で共通化。README に制限、案件 outputs/release-prep/plan.md に To v0.3.0-rc.24 と個別承認を明記。
修正前の一時コピーで Python 9件と Go TestConfirmed の失敗を確認。修正後は Python 指定4群135件、Go ./extensions/relay 合格。PowerShell の子プロセスのみ RemoteSigned、終了後に全スコープ Undefined を確認。
実記録を更新順・読み取り専用で走査し、メモリ上で照合用の印を補って検証。Codex 225ファイル657ターン20種類、別IDは item_completed 1件。最終返答649件すべて token_usage_record → token_count → task_complete、消失0。Claude 691ファイル982区間53種類、human 割り込みで16件取消、予期しない消失0。種類別件数は案件 outputs/release-prep/session-counts-c92f.json。
未コミット。照合値更新・全体再検証・再レビュー・本番切替なし。Claude Code のレビュー待ち（中継 20261230-145915-c92f）。

更新: 2026-12-30 14:49（実装 Codex relay 0c92・5c00、コミットと検証 Claude Code ai-org fdcc43bb。候補 106de60、レビュー待ち）

新しい候補は 106de60d9823e95b695a89d5e11b15d6783607a0（修正本体は 733afb1）。Python の全試験に合格し照合値を更新。
候補 0ae22df（修正本体 63079d0、HEAD 9aa8c9d）の全体検証合格（928件、スキップ29）。Claude・Gemini とも要修正。今回の変更には全体検証・再レビュー未実施。Claude Code のレビュー待ち（中継 20261230-144225-5c00）。
Claude 重大1・2と軽微1・4：Python・Go で既知の通知だけを除き、利用者の本文、別ターン、中断は旧依頼を無効化。通知前の未確定分だけ破棄。今回の ID と正規の末尾の印がある最新の完了返答を、通知や印なしの後続返答から保護。新しい指示や中断を優先し、旧依頼の確定分も無効化。質問回答は同じターンの続き。軽微2・3と Gemini 14:28 の重大3件：案件 outputs/release-prep/plan.md にビルド順、復旧時の排他と再実行、再停止・復元、実AI初回1件を記載。ハッシュは旧候補。配備・実機試験なし。
実記録を更新順に全 JSONL（Claude 690、Codex 223、各ファイルの最初の user より後、各走査1分以内）で集計。Claude は道具結果14698、メタ140（通知由来1を含む）、要約40、タスク通知276、通知由来 relay 4、リマインダー2個＋関連会話イベント164、3個＋同イベント8。中断12・コマンド2・human のリマインダー付き48は利用者側。Codex は AGENTS 単独13・環境併記1、環境単独13、質問回答48。同じ turn_id に通常文もあるため一律除外しない。
5c00 で一括・分割読み取りの失敗を Python・Go で修正前に再現。修正後は指定 Python 4モジュール133件、Go ./extensions/relay 合格（試験プロセス限定 RemoteSigned、一時キャッシュ）。前回 0c92 は修正前に Python・Go 各12例の失敗を確認。指定 Python 4モジュール132件合格（初回7件失敗、試験子プロセス限定 RemoteSigned で再試験）、Go ./extensions/relay 合格。一時キャッシュ使用。次は差分確認とコミット、照合値更新、全体検証、独立再レビュー。使用版 rc.22 維持。

更新: 2026-12-30 14:22（実装 Codex relay 9242、コミットと検証 Claude Code ai-org fdcc43bb。候補 0ae22df、レビュー待ち）

新しい候補は 0ae22dfd5edff5600281b9858f36408adfe4676e（修正本体は 63079d0）。Python の全試験に合格し照合値を更新。レビュー原文は案件 outputs/release-prep の claude-review-5.md と gemini-review-5.txt。
f7ab0a7（修正本体6ca79a1、HEAD bb227ba）の全体検証合格（928件、スキップ29）。Claude・Gemini とも要修正。今回の変更は未コミット。Claude Code のレビュー待ち（中継 20261230-141216-9242）。
A は案件 outputs/release-prep/plan.md に予約用GUI版と手動版、lead、切替・復旧前後の停止と保留の照合を明記。f7ab0a7 の実行物2本で隔離試験12件合格。B は自動通知後の依頼維持、対象記録の行追加による待ち時間延長、未発見時の一度の案内を実装。
修正前に追加3試験で再現。修正後は relay の指定4モジュール130件合格（既定ではPS1の7件が拒否、子プロセスのみRemoteSignedで再試験、終了後全スコープ元値一致）。実画面・本番切替と復旧は未検証。次は所有者環境で照合値更新・コミット・全体検証・独立再レビュー。配備不可。

更新: 2026-12-30 14:03（実装 Codex relay f91c、コミットと検証 Claude Code ai-org fdcc43bb。候補 f7ab0a7、レビュー待ち）

新しい候補は f7ab0a7859d49c071f9140ccbc50216cdc6c2b5a（修正本体は 6ca79a1）。利用者の指示（12/30）で、実装は Codex、Claude はしばらくレビューだけ。Python の全試験に合格し照合値を更新。
0b49928 の全体検証は合格（928件、HEAD ac310c9）。Claude 承認（軽微10）、Gemini 要修正（重大2）。B は通常チャットで境界を必須とし、コードは探索中も含め完了記録を待つ。30秒後も低頻度で探索。A は固定版53cc059と使用版の同時更新・復旧手順を案件 outputs/release-prep/plan.md に記録。配備まで未解消。README に relay clear-stop を追記。
修正前に回帰試験6件の失敗を確認。修正後は relay の指定4モジュール127件合格（子 PowerShell のみ RemoteSigned、終了後設定一致）。Go 版は CLI、同じ画面経路なし。実画面・実配備・修正版全体検証は未実施。所有者側でコミット、legacy.sha256 更新、全体検証、編集権返却。Claude Code のレビュー待ち（中継 20261230-135436-f91c）。再送なし。
