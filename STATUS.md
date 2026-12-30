# ai-org 開発状況

更新: 2026-12-30 11:42（Claude Code ai-org a8dbc3b5 使用版の切り替えは中止、Gemini の重大2件の修正待ち）

使用版の候補 2de6935 への切り替えは中止。利用者の承認後、10:53 の測定で画面が on だったため Gemini のレビューを受け、3回とも要修正（10:59〜11:02、outputs/release-prep/gemini-review*.txt）。0:53 の消灯例外の判定は使わない。Claude は承認（重大0件）。使用版は rc.22 のまま。タグ、自動運転の停止、push はしていない。
未解決の重大2件（どちらも rc.22 から同じ動き）：A 切り替えの戻しを確認できない時、人が release-pending.json と STOP を手順に反して消すと予約実行が始まる。B 通常の中継で、返答の途中にある今回の relay-id 付きの印が最後の行より優先される（Claude の軽微4と同じ）。
次：outputs/release-prep/handoff.md。A・B をまとめて直し、全体検証とレビューを受け直して、新しい候補で切り替えの確認を取り直す。往復が3回に達したので、新しい短い会話で行う。

更新: 2026-12-30 10:57（Codex ai-org P2-42 共通排他1056）

P2-42（S・未受入）fc3d7ad。子 outputs/gate_windows_test.go・session_windows_test.go で起動中の模擬回収と回収中の起動による診断ロック残留を各3/3再現。予約パス単位の共通排他で両順序各3/3合格。gate.ps1・session.ps1 -Native <repo>\native 各3周（overlap-before/gate/session.txt）。10:57 review-display on、Claude未審査・Gemini後回し、本体未統合。次は別承認の回収経路でも起動側と同じ予約パスを使い競合を確認。

更新: 2026-12-30 10:42（Codex ai-org P2-42 起動判定1040）

P2-42（S・未受入）f66c95b。子 outputs/gate_windows_test.go で回収開始記録の作成・書込・同期・模擬回収直後に終了42。再起動後に新規起動へ進む12/12を再現。診断ロック取得後に probe.reservation を確認し、不明・存在時は停止。gate.ps1 -Native <repo>\native 3周合格、4段階×3で初回・再試行とも拒否、記録保持（launch-gate.txt / launch-blocked.txt）。10:41 review-display off、Gemini未依頼、Claude未審査。本体未統合。次は確認直後に回収が始まる競合を共通排他で防ぐ。

更新: 2026-12-30 10:26（Codex ai-org P2-42 回収後1025）

P2-42（S・未受入）9a5824f。子 outputs/session_windows_test.go で模擬回収成功後、C記録前に先行プロセスを終了（73）。3/3で先行側の痕跡1件のみ、後続拒否、両B・started保持。回収前の中断9/9、通常競合3/3も合格。session.ps1 -Native <repo>\native（post-effect-session.txt）。10:25 review-display off、Gemini未依頼、Claude未審査。本体未統合・実回収なし。次は結果不明時に新規起動も止まるか、起動判定と予約記録の接続を確認。

更新: 2026-12-30 10:11（Codex ai-org P2-42 異常終了1011）

P2-42（S・未受入）b680a62。子 outputs/session_windows_test.go で別承認の2プロセスがBを同期後、先行側を開始記録の作成・書込・同期直後に終了（73）。終了確認後の後続側は9/9で既存記録により拒否、模擬回収0、両B・開始記録保持。通常競合3/3で1回。session.ps1 -Native <repo>\native 合格（process-crash-session.txt）。10:11 review-display off、Gemini未依頼、Claude未審査。本体未統合・実回収なし。次は模擬回収の副作用後、C記録前に先行側が終了した場合の二重回収防止を検証。

更新: 2026-12-30 09:56（Codex ai-org P2-42 別プロセス0955）

P2-42（S・未受入）eaa2f6a。子 outputs/session_windows_test.go で別承認を持つ2プロセスをB同期後に同じ予約で競合させ、3/3で模擬回収1回、他方は既存記録で拒否。C・B・started保持、再使用6/6拒否。session.ps1 -Native <repo>\native 合格（process-session.txt）。09:56 review-display off、Gemini未依頼、Claude未審査。本体未統合・実回収なし。次は先行プロセスが開始記録作成後に異常終了した場合の競合側の停止を確認。

更新: 2026-12-30 09:41（Codex ai-org P2-42 競合0940）

P2-42（S・未受入）4fd5d84。子 outputs/session_windows_test.go で別承認2件のB同期後に同一予約へ同時に進めた。3/3で模擬回収1回、他方は既存記録で拒否。C・B・started保持、再使用6/6拒否。session.ps1 -Native <repo>\native 合格（concurrent-session.txt）。09:41 review-display off、Gemini未依頼、Claude未審査。本体未統合・実回収なし。次は同じ競合を別プロセス間で確認。

更新: 2026-12-30 09:26（Codex ai-org P2-42 中断0925）

P2-42（S・未受入）73f2f20。子 outputs/session_windows_test.go と gate_windows_test.go で模擬回収の開始記録を作成直後・書込直後・同期直後にプロセス終了。別プロセスで各3件、計9件の記録を保持し再試行18/18拒否、回収呼出0。gate.ps1 と session.ps1 -Native <repo>\native 合格（interrupt-gate.txt、interrupt-session.txt）。09:26 review-display off、Gemini未依頼、Claude未審査。本体未統合、実回収・電源断は未試験。次は同一予約に別承認が同時に届いたとき回収が1回に限られるか確認。
