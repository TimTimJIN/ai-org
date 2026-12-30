# ai-org 開発状況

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

更新: 2026-12-30 13:15（Claude Code ai-org db1cb9dd 候補 0b49928、レビュー待ち）

923e151 の独立レビュー（要修正、重大1・軽微10）を直した。新しい候補は 0b499286507e96ddf020a68b92d2af50cdb7ace3（修正本体は 7bd3f0b）。通常の中継は、終わったか分からない画面では、最後の行が今回の ID の付いた印の時だけ受け取り、後ろに知らない文があれば記録か画面の変化を待つ。待つ上限で理由を示して止まる。confirm-recovery は拒否の理由を名指しする。
確認：Python の全試験に合格し照合値を更新、Go は変更したパッケージに合格、中継の新しい試験は直す前のコードで失敗。全体検証はこの記録の後の finish で行う（合格しないと編集権は返らない）。実際のアプリの画面では未確認。
残る制限：コードの行き先で記録が見つからず画面だけで受け取る時、返答の後ろに入力欄などの文字が並ぶと、正しい返答でも止まる（README に記載）。次：Claude Code の新しい会話のレビュー、画面が on なら Gemini。使用版は rc.22 のまま。タグ、切り替え、push はしていない。

更新: 2026-12-30 12:52（Claude Code ai-org db1cb9dd 候補 923e151、レビュー待ち）

候補 65e4dd9 の3点を直した。新しい候補は 923e1515fdfcbcd055123e85ee456b1c7dc1f480（修正本体は 514651c）。1 releasejournal を層の分類に登録。2 通常の中継は、返答の後ろの操作欄を画面の境界で切り、取れないときは実測した行だけを除く。知らない文が続けば止まる。3 confirm-recovery で、中断の3つの状態（activated の後に pending だけ残る、begin の直後、begin の前）から戻れる。履歴の追記は失敗したら書く前の長さに戻す。
確認：Python の全試験に合格（tools/check.py --require-mcp）し照合値を更新。Go は変更したパッケージに合格。新しい試験は直す前のコードで失敗することを確認。全体検証の1回目は不合格（製品の試験の失敗ではなく、新しい試験の skip を規則が拒否）。試験を直し、2回目で合格（HEAD 7ceeb15、42パッケージ、最上位の試験927件、失敗0、スキップ29）。実機のアプリの画面では未確認。
次：Claude Code の新しい会話のレビューと、画面が on なら Gemini のレビュー。直さなかった軽微は outputs/release-prep/plan.md。使用版は rc.22 のまま。タグ、切り替え、push はしていない。

更新: 2026-12-30 12:38（Claude Code ai-org 96ec19de 候補 65e4dd9 は要修正）

候補 65e4dd9 には切り替えられない。全体検証（b4785af、dev.exe finish）は不合格で、失敗は TestBoundaries の1件（releasejournal が層の分類に未登録。合格1,953、スキップ29）。Claude Code の独立レビューは要修正（重大2・軽微10）。Gemini には未依頼。
重大：1 アプリ画面から読む通常の中継で、印の後ろの操作欄の文字のため正しい返答でも止まる（今回の修正で入った後退。関数で再現、実機は未確認）。2 切り替えが途中で止まった3つの状態で confirm-recovery が使えない（安全側に止まる）。
次：案件の outputs/release-prep/fix-task-2.md（原文は claude-review-2.md）。使用版は rc.22 のまま。編集権は 96ec19de が保持。タグ、切り替え、push はしていない。
