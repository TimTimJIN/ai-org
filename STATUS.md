# ai-org 開発状況

更新: 2026-12-30 02:26（Codex ai-org P2-42 交代0226）

P2-42（S・未受入）3c056b2 と子 outputs/pause_windows_test.go。duringSuccessorSwap・issuePauseSuccessorSwap 各3/3で後任承認後に同じ停止世代で第三者へ交代。古い承認による模擬復旧を第三者の保有中・返却後とも拒否し、編集権を保護。復旧記録1件不変・許可発行0。子 pause.ps1 20試験各3回合格。02:25 review-display off、Gemini未依頼、Claude未審査。本体未統合・実復旧なし。次は事前点検後から復旧直前の間に交代を挿入し、復旧処理自体の再照合を検証。

更新: 2026-12-30 02:12（Codex ai-org P2-42 後任0211）

P2-42（S・未受入）120ddbd と子 outputs/pause_windows_test.go。issuePauseSuccessor・duringSuccessor 各3/3で、同じ停止世代・監視対象のまま旧編集権への再承認を拒否し、後任を指定した新承認で模擬復旧・許可発行に成功。両承認の再利用を拒否、旧記録不変・後任記録1件。子 pause.ps1 20試験各3回合格。02:11 review-display off、Gemini未依頼、Claude未審査。本体未統合・実復旧なし。次は後任への承認から復旧までに第三者へ交代した場合の拒否を確認。

更新: 2026-12-30 01:57（Codex ai-org P2-42 別担当0156）

P2-42（S・未受入）3689d6c と子 outputs/pause_windows_test.go。模擬復旧後の停止・再開（issuePause、during）後に後任が編集権を取得。旧要求の再試行と旧対象への再承認を各3/3拒否し、後任の編集権を維持。後任返却後も再試行拒否、復旧記録1件不変・許可発行0。子 pause.ps1 20試験各3回合格。01:56 review-display off、Gemini未依頼、Claude未審査。本体未統合・実復旧なし。次は後任の取得で発生する拒否と旧対象の不一致による拒否を区別し、正しい後任の要求が通る対照を確認。

更新: 2026-12-30 01:42（Codex ai-org P2-42 発行前0140）

P2-42（S・未受入）a3811ed と子 outputs/pause_windows_test.go。模擬復旧後、許可発行前に停止する issuePause と停止・再開する during で各3/3発行拒否。停止中・再開後の再試行と再開後の再承認でも旧編集権の再復旧なし、復旧記録1件の内容不変、券消費0。子 pause.ps1 20試験各3回合格。01:42 review-display off、Gemini未依頼、Claude未審査。本体未統合・実復旧なし。次は再開後に別担当が取得した編集権を旧要求の再試行が損なわないか確認。

更新: 2026-12-30 01:27（Codex ai-org P2-42 再承認0126）

P2-42（S・未受入）04368af と子 outputs/pause_windows_test.go。模擬復旧直前の停止で拒否後、停止から再開する場合と再開済みの場合に同じ最新要求を再承認。旧承認はID転記後も拒否、新承認2件同時提示で成功1・復旧記録1、各3/3。子 pause.ps1 20試験各3回合格。01:27 review-display off、Gemini未依頼、Claude未審査。本体未統合・実復旧なし。次は復旧成功後、許可発行前に停止した場合の再試行と記録の整合を確認。

更新: 2026-12-30 01:12（Codex ai-org P2-42 停止0111）

P2-42（S・未受入）bcd0cf6 と子 outputs/pause_windows_test.go で、新承認の検査後、模擬復旧直前に停止要求を挿入。停止中・停止後再開の両方で各3/3拒否、旧編集権維持、復旧記録・許可発行・券消費ゼロ。子 outputs/pause.ps1 20試験各3回合格。01:12 review-display off、Gemini依頼なし、Claude未審査。本体未統合・実復旧なし。次は拒否後、最新の停止要求に対応する再承認で1回だけ復旧できるか確認。

更新: 2026-12-30 00:53（Claude Code ai-org a8dbc3b5 使用版候補の準備完了・利用者の確認待ち）

使用版の候補 2de693559434ec106112b1fff820b88f4882c078 は、レビューと全体検証が済み、切り替えてよいかの利用者の確認待ち。
消灯例外：2026-12-30T00:53:15+09:00 に review-display off。Gemini には送っておらず、合格扱いにしない。Claude の実モデルレビューは承認（重大0件、軽微11件、outputs/release-prep/claude-review.md）。未解消の重大指摘0件。0:43 の測定は on で、その時の送信は入力欄0件で止まった（.sent なし）。
全体検証：00:52 合格（05ef11f、41パッケージ、917件）。候補の後は STATUS の記録だけ。
次：利用者の承認後、切り替えの直前に画面を測り直す。off なら OffReview の形式、on なら先に Gemini のレビューが必要。手順は outputs/release-prep/plan.md。3:09 の予測の記録が終わってから行う。使用版の切り替え、タグの作成、push はしていない。

更新: 2026-12-30 00:48（Claude Code ai-org a8dbc3b5 使用版候補の Claude レビュー承認）

使用版の候補 2de6935（使用中は rc.22）の Claude 実モデルレビューは承認。重大0件、軽微11件（読み取りだけ。試験は実行していない）。全文は案件の outputs/release-prep/claude-review.md。軽微は候補を変えずに残した。
Gemini：画面は on なので必須だが、未送信。00:43 頃の1回も入力欄0件で送信前に止まり、.sent なし。アプリは窓の枠とメニューのボタンしか読めない。
全体検証：候補の後は STATUS の記録だけなので、この記録を含む main で finish の検証として行う。
次：利用者が Gemini アプリの入力欄を表示した後に gemini-app.ps1 で1回送る。重大指摘が0件なら、切り替えてよいかを利用者に聞く。使用版の切り替え、タグの作成、push はしていない。
