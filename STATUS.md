# ai-org 開発状況

更新: 2026-12-30 10:11（Codex ai-org P2-42 異常終了1011）

P2-42（S・未受入）b680a62。子 outputs/session_windows_test.go で別承認の2プロセスがBを同期後、先行側を開始記録の作成・書込・同期直後に終了（73）。終了確認後の後続側は9/9で既存記録により拒否、模擬回収0、両B・開始記録保持。通常競合3/3で1回。session.ps1 -Native <repo>\native 合格（process-crash-session.txt）。10:11 review-display off、Gemini未依頼、Claude未審査。本体未統合・実回収なし。次は模擬回収の副作用後、C記録前に先行側が終了した場合の二重回収防止を検証。

更新: 2026-12-30 09:56（Codex ai-org P2-42 別プロセス0955）

P2-42（S・未受入）eaa2f6a。子 outputs/session_windows_test.go で別承認を持つ2プロセスをB同期後に同じ予約で競合させ、3/3で模擬回収1回、他方は既存記録で拒否。C・B・started保持、再使用6/6拒否。session.ps1 -Native <repo>\native 合格（process-session.txt）。09:56 review-display off、Gemini未依頼、Claude未審査。本体未統合・実回収なし。次は先行プロセスが開始記録作成後に異常終了した場合の競合側の停止を確認。

更新: 2026-12-30 09:41（Codex ai-org P2-42 競合0940）

P2-42（S・未受入）4fd5d84。子 outputs/session_windows_test.go で別承認2件のB同期後に同一予約へ同時に進めた。3/3で模擬回収1回、他方は既存記録で拒否。C・B・started保持、再使用6/6拒否。session.ps1 -Native <repo>\native 合格（concurrent-session.txt）。09:41 review-display off、Gemini未依頼、Claude未審査。本体未統合・実回収なし。次は同じ競合を別プロセス間で確認。

更新: 2026-12-30 09:26（Codex ai-org P2-42 中断0925）

P2-42（S・未受入）73f2f20。子 outputs/session_windows_test.go と gate_windows_test.go で模擬回収の開始記録を作成直後・書込直後・同期直後にプロセス終了。別プロセスで各3件、計9件の記録を保持し再試行18/18拒否、回収呼出0。gate.ps1 と session.ps1 -Native <repo>\native 合格（interrupt-gate.txt、interrupt-session.txt）。09:26 review-display off、Gemini未依頼、Claude未審査。本体未統合、実回収・電源断は未試験。次は同一予約に別承認が同時に届いたとき回収が1回に限られるか確認。

更新: 2026-12-30 09:12（Codex ai-org P2-42 初回0911）

P2-42（S・未受入）936d0df。子 outputs/gate_windows_test.go で初回の模擬回収結果が不明でも別承認で二重実行する事象を6/6再現。予約の開始記録を初回と再試行で共用し、結果不明後は6件で別承認を各2回拒否、開始前の失敗は6件で別承認による回収1回のみ許可。gate.ps1 -Native <repo>\native 3回合格（initial-before.txt、initial-gate.txt）。09:12 review-display off、Gemini未依頼、Claude未審査。本体未統合・実回収なし。次は開始記録の作成・同期中断を注入し、再起動後も結果不明なら停止するか確認。

更新: 2026-12-30 08:57（Codex ai-org P2-42 二重0855）

P2-42（S・未受入）e7d2eb1。子 outputs/session_windows_test.go と gate_windows_test.go で模擬回収成功後のC記録失敗を専用エラーで区別。別承認の二重回収6/6を再現し、予約単位の開始記録を排他作成・同期後に回収する試作で書込・同期失敗後各3/3、通常成功後6/6拒否。session.ps1 と gate.ps1 -Native <repo>\native 各3回合格（receipt-before/session/gate.txt）。08:57 review-display off、Gemini未依頼、Claude未審査。本体未統合・実回収なし。次は初回回収にも同じ記録を適用し、開始後の結果不明時に別承認でも停止を維持する試験。

更新: 2026-12-30 08:41（Codex ai-org P2-42 同期0841）

P2-42（S・未受入）5c3040d。子 outputs/session_windows_test.go に模擬回収成功後の消費済みC書込・同期失敗を注入。各3/3で呼出1回、復旧後も再使用・同一パス再発行を拒否。書込失敗はB、同期失敗はC可視（電源断後の永続性未確認）。session.ps1 と gate.ps1 -Native <repo>\native 各3回合格（consume-session.txt、consume-gate.txt）。08:41 review-display off、Gemini未依頼、Claude未審査。本体未統合・実回収なし。次は消費記録失敗を回収失敗と区別し、別承認での二重回収を防ぐ。

更新: 2026-12-30 08:27（Codex ai-org P2-42 一回0826）

P2-42（S・未受入）2163f19。子 outputs の隔離試験で模擬回収成功後の同一承認再使用6/6を再現。session_windows_test.go と gate_windows_test.go で回収成功時に消費済みCを同期し、再使用6/6拒否、失敗B・通常起動Rを維持。gate.ps1 と session.ps1 -Native <repo>\native 各3回合格（once-before/after/session.txt）。08:27 review-display off、Gemini未依頼、Claude未審査。本体未統合・実回収なし。次は成功後のC書込み・同期失敗時にも回収を再実行しないことを検証。
