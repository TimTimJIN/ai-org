# ai-org 開発状況

更新: 2026-12-30 06:42（Codex ai-org P2-42 先行0641）

P2-42（S・未受入）c1fe6ee。子 outputs/gate_windows_test.go に診断ロック・復旧記録・予約情報の先行書込ハンドル試験を追加。共有違反18/18、模擬回収0、途中取得分36/36の名前変更と復元成功、競合解消後18/18で1回だけ模擬回収。gate.ps1 -Native <repo>\native 3回合格（prior-writer.txt）。06:41 review-display off、Gemini未依頼、Claude未審査。本体未統合・実回収なし。次は模擬回収自体がエラーを返した場合の解放と再診断拒否を確認。

更新: 2026-12-30 06:27（Codex ai-org P2-42 保護0626）

P2-42（S・未受入）f11365e。子 outputs/gate_windows_test.go で照合後の予約・診断ロック・復旧記録・予約情報の名前変更24/24成功を再現。照合前から模擬回収終了まで読み取り共有のみで開き、名前変更24/24・書込用オープン18/18を拒否、解放後24/24名前変更成功。gate.ps1 -Native <repo>\native 全3回合格（pin-before.txt、pin.txt）。06:26 review-display off、Gemini未依頼、Claude未審査。本体未統合・実回収なし。次は先行する書込ハンドルがある場合の模擬回収0と途中取得分の解放を確認。

更新: 2026-12-30 06:12（Codex ai-org P2-42 置換0611）

P2-42（S・未受入）e92dd2b。子 outputs/gate_windows_test.go で予約ディレクトリと診断ロックの同内容置換を各6/6誤受入。WithLock 内で Lstat と SameFile により種類と同一性を確認し12/12拒否。gate.ps1 -Native <repo>\native 全3回成功、再読24/24合格（identity-before.txt、identity.txt）。06:12 review-display off、Gemini未依頼、Claude未審査。本体未統合・実回収なし。次は同一性確認後から模擬回収までの置換を隔離検証。

更新: 2026-12-30 05:57（Codex ai-org P2-42 再照合0556）

P2-42（S・未受入）ec063a9。子 outputs/gate_windows_test.go で復旧記録・予約情報の差替と欠落による旧情報の誤受入を24/24再現。WithLock内で両ファイルを読み直し、元の内容と一致しなければ模擬回収を拒否。gate.ps1 -Native <repo>\native 全3回成功、24/24拒否、後任競合6/6成功（reload-before.txt、reload.txt）。05:56 review-display off、Gemini未依頼、Claude未審査。本体未統合・実回収なし。次は内容が同一の別の予約ディレクトリへの置換を隔離検証。

更新: 2026-12-30 05:42（Codex ai-org P2-42 排他0541）

P2-42（S・未受入）157b5fd。子 outputs/gate_windows_test.go で復旧照合直後に別のStoreから編集権を取得できる競合を6/6再現。照合から模擬回収までstore.WithLock内に収め、Claude・Codex両段階で6/6 ErrBusy、解除後の後任取得成功、診断ロックと予約保持。gate.ps1 -Native <repo>\native 全3回成功（race-before.txt、race.txt）。05:42 review-display off、Gemini未依頼、Claude未審査。本体未統合・実回収なし。次は照合前に読み込んだ復旧記録と予約情報の差し替えを隔離検証。

更新: 2026-12-30 05:27（Codex ai-org P2-42 残存0526）

P2-42（S・未受入）8c6040b。子 outputs/gate_windows_test.go で復旧前の所有者情報と正規Recover後の記録を組み合わせて中断を模擬。旧編集権残存・読取失敗・後任ありの誤判定18/18を再現し、InspectOwner成功かつ所有者なしを照合条件に追加。gate.ps1 -Native <repo>\native で18/18拒否、正常6/6、既存異常114/114拒否（owner-before.txt、owner.txt）。05:25 review-display off、Gemini未依頼、Claude未審査。本体未統合・実解除なし。次は照合と回収の間に後任が取得する競合を隔離検証。

更新: 2026-12-30 05:12（Codex ai-org P2-42 記録名0511）

P2-42（S・未受入）d4535f9。子 outputs/gate_windows_test.go で正規Recoverと同じ5項目から記録名を再計算。同一編集権IDで担当・開始時刻・確認者・理由・記録名のいずれかが違う場合の誤一致30/30を再現後、全件拒否。gate.ps1 -Native <repo>\native で正常6/6一致、異常19種114/114拒否、再診断遮断・ロックと予約保持（filename-before.txt、filename.txt）。05:11 review-display off、Gemini未依頼、Claude未審査。本体未統合・実解除なし。次は復旧記録作成後に旧編集権が残った未完了状態を隔離検証。

更新: 2026-12-30 04:57（Codex ai-org P2-42 重複0456）

P2-42（S・未受入）cd56a5a。子 outputs/gate_windows_test.go で復旧記録と予約を項目名・件数・非空文字列まで照合。重複・大小文字違い・未知項目など7種の誤一致42/42を再現後に修正。gate.ps1 -Native <repo>\native で正常6/6一致、異常14種84/84拒否、別プロセス再診断拒否・ロックと予約保持（ambiguous-before.txt、ambiguous.txt）。04:57 review-display off、Gemini未依頼、Claude未審査。本体未統合・実解除なし。次は同じ編集権IDで復旧記録の内容と記録名が不一致の場合を隔離検証。
