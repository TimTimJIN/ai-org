# ai-org 開発状況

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

更新: 2026-12-30 12:32（Claude Code ai-org 96ec19de 重大2件の修正をコミット、レビュー待ち）

Codex が書いた重大2件の修正（切り替えの復旧、通常の中継の印）を、利用者の承認を得て編集権を recover で戻し、Claude Code がコミットした。新しい候補は 65e4dd9ccae268ef3e5e003b3af723b978f223b3。Codex はサンドボックスで .git に書けないため、次に Codex へ実装を頼むときも、コミットと finish は所有者の環境で行う必要がある。
確認：Python の全試験に合格（tools/check.py --require-mcp、6群）し、照合値を更新。実際の release-history.jsonl（38件）を新しい判定で読み、Python・Go とも停止扱いにならない。全体検証は finish で行う。
次：Claude Code の新しい会話と、画面が on なら Gemini のレビュー。重大0件なら、切り替えてよいかを利用者に聞く。使用版は rc.22 のまま。タグ、切り替え、push はしていない。

更新: 2026-12-30 12:18（Codex ai-org 切り替え復旧と中継の印・中断）

基点 7729fec。履歴未完了・破損時の予約、再開、切り替えを拒否し、STOP を維持する confirm-recovery を追加。通常中継も最後の空でない行だけで判定。修正前に一時コピーで再現。Go 4パッケージ合格、Python 自動運転49件中48合格・1スキップ、中継141件合格（Git環境変数の影響で一時リポジトリ試験を先に実行）。12:16 review-display on、両モデル未審査。Claude Code のレビュー待ち（中継 20261230-121106-7303）。
.git が読み取り専用で git add 不可。finish の全体検証は go list で Git 所有者不一致により中断（終了128）、編集権保持。リポジトリ所有者の環境でコミットと finish を再実行後にレビューへ。使用版・タグ・実運転・push は変更なし。

更新: 2026-12-30 11:42（Claude Code ai-org a8dbc3b5 使用版の切り替えは中止、Gemini の重大2件の修正待ち）

使用版の候補 2de6935 への切り替えは中止。利用者の承認後、10:53 の測定で画面が on だったため Gemini のレビューを受け、3回とも要修正（10:59〜11:02、outputs/release-prep/gemini-review*.txt）。0:53 の消灯例外の判定は使わない。Claude は承認（重大0件）。使用版は rc.22 のまま。タグ、自動運転の停止、push はしていない。
未解決の重大2件（どちらも rc.22 から同じ動き）：A 切り替えの戻しを確認できない時、人が release-pending.json と STOP を手順に反して消すと予約実行が始まる。B 通常の中継で、返答の途中にある今回の relay-id 付きの印が最後の行より優先される（Claude の軽微4と同じ）。
次：outputs/release-prep/handoff.md。A・B をまとめて直し、全体検証とレビューを受け直して、新しい候補で切り替えの確認を取り直す。往復が3回に達したので、新しい短い会話で行う。

更新: 2026-12-30 10:57（Codex ai-org P2-42 共通排他1056）

P2-42（S・未受入）fc3d7ad。子 outputs/gate_windows_test.go・session_windows_test.go で起動中の模擬回収と回収中の起動による診断ロック残留を各3/3再現。予約パス単位の共通排他で両順序各3/3合格。gate.ps1・session.ps1 -Native <repo>\native 各3周（overlap-before/gate/session.txt）。10:57 review-display on、Claude未審査・Gemini後回し、本体未統合。次は別承認の回収経路でも起動側と同じ予約パスを使い競合を確認。
