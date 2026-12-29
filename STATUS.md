# ai-org 開発状況

更新: 2026-12-30 04:57（Codex ai-org P2-42 重複0456）

P2-42（S・未受入）cd56a5a。子 outputs/gate_windows_test.go で復旧記録と予約を項目名・件数・非空文字列まで照合。重複・大小文字違い・未知項目など7種の誤一致42/42を再現後に修正。gate.ps1 -Native <repo>\native で正常6/6一致、異常14種84/84拒否、別プロセス再診断拒否・ロックと予約保持（ambiguous-before.txt、ambiguous.txt）。04:57 review-display off、Gemini未依頼、Claude未審査。本体未統合・実解除なし。次は同じ編集権IDで復旧記録の内容と記録名が不一致の場合を隔離検証。

更新: 2026-12-30 04:41（Codex ai-org P2-42 照合0441）

P2-42（S・未受入）7bb7f97。子 outputs/gate.ps1 -Native <repo>\native で模擬予約に編集権ID・試行ディレクトリ名・段階を記録し正規Recover記録と照合。正常6/6一致。記録欠落・紐付け欠落・別ID・別試行・別段階・破損は36/36照合拒否、別プロセス再診断も拒否、ロック・予約保持（binding.txt）。照合のみで解除不可。04:41 review-display off、Gemini未依頼、Claude未審査。本体未統合。次は重複キー・大文字小文字違いの曖昧な記録を拒否する試験。

更新: 2026-12-30 04:26（Codex ai-org P2-42 回復0426）

P2-42（S・未受入）49f4291。子 outputs/gate.ps1 -Native <repo>\native で隔離した模擬案件の編集権と診断ロックを照合。両段階で異常終了後、誤った編集権IDの拒否・正規Recover成功・後任取得後の旧ID再利用拒否の各時点で再診断18/18拒否、呼出し0、同一ロック・予約を保持。12項目各3/3合格（recover-gate.txt）。04:26 review-display off、Gemini未依頼、Claude未審査。本体未統合・実案件の復旧なし。次は復旧記録と診断試行の対応が欠けた場合・別試行の場合の解除拒否を隔離検証。

更新: 2026-12-30 04:11（Codex ai-org P2-42 既存0411）

P2-42（S・未受入）8ff3fef。子 outputs/gate.ps1 -Native <repo>\native で1年前の所有者不明ファイル・旧形式ディレクトリを検証。別プロセス各2回×3組、計12回すべて診断拒否、模擬呼出し0、同一物・更新時刻・内容を保全。旧形式のアクセス拒否を区別して試験を修正、10項目各3/3合格（existing.txt）。04:11 review-display off、Gemini未依頼、Claude未審査。本体未統合。次は正規recoverと診断ロックの接続条件を照合。

更新: 2026-12-30 03:56（Codex ai-org P2-42 置換0356）

P2-42（S・未受入）528e9a6。子 outputs/gate.ps1 -Native <repo>\native で診断中のロック置換後に後任のファイルを誤削除する事象を6/6再現。隔離試作で排他的にファイルを新規作成し、置換を拒否。正常時のみ取得ハンドルで削除。両段階の置換・異常終了など8項目各3/3合格（replace-before.txt、replace.txt）。03:56 review-display off、Gemini未依頼、Claude未審査。本体未統合。次は既存の所有者不明ファイル・旧形式ディレクトリで呼出し0と内容保全を確認。

更新: 2026-12-30 03:41（Codex ai-org P2-42 異常終了0341）

P2-42（S・未受入）e6ca66e。子 outputs/gate.ps1 -Native <repo>\native で先行診断の異常終了（予約作成直後に模擬プロセスが終了コード42で退出）を検証。Claude側・Codex側とも3/3で別プロセスの再取得拒否、模擬呼出し0、同一ロック・予約維持（crash.txt）。03:41 review-display off、Gemini未依頼、Claude未審査。本体未統合。次は診断中にロックが別所有者のものに置換された場合の誤削除を隔離試験する。

更新: 2026-12-30 03:26（Codex ai-org P2-42 同時診断0325）

P2-42（S・未受入）ddd33f7。子 outputs/gate.ps1 -Native <repo>\native で診断共通ロックの隔離試作を検証。先行診断の両段階で別プロセスの模擬呼び出し各0、同じロックを維持。正常終了後は別プロセスで2呼び出し、残存0。停止未確認後の遮断を含め各3/3合格（process.txt）。03:26 review-display off、Gemini未依頼、Claude未審査。本体未統合。次は先行プロセスの異常終了を模擬し、残ったロックで再取得を拒否できるか検証。

更新: 2026-12-30 03:12（Codex ai-org P2-42 診断遮断0311）

P2-42（S・未受入）518b677。子 outputs/gate.ps1 -Native <repo>\native で共有ディレクトリに診断単位のロックを置く隔離試作を検証。Claude側・Codex側の停止未確認後は各3/3で再試行の模擬呼出し0、ロック・予約維持。正常時は3/3で診断2回計4呼出し、残存0。03:11 review-display off、Gemini未依頼、Claude未審査。本体未統合。次は別プロセスからの同時診断を模擬し、先行診断中の後続遮断を検証。
