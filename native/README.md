# native（Go の部品）

ai-org の Windows 向けの Go の部品。Go の標準ライブラリだけを使う（module `ai-org/native`、Go 1.25 以上）。

## internal/casestore（P1-45）

案件1件の編集記録（`.editing` の下）を読み書きする、本番用のファイル境界。P1-46 で作業コマンドから使う予定。

```go
s, err := casestore.Open(casesDir, "case-<32桁の小文字16進>") // casesDir は信頼済みの絶対パス
defer s.Close()
err = s.WithLock(func() error { // .editing\gate の先頭1バイトを排他ロック（Python の hub と同じ範囲）
    b, err := s.Read("work-control.json")   // ないときは fs.ErrNotExist
    ...
    return s.Replace("work-control.json", next) // 原子的な置換
})
err = s.Create("owner.json", data) // 既存は上書きせず fs.ErrExist
err = s.Remove("owner.json")
```

- 案件：`casesDir` 直下の `case-` ＋ 小文字16進32桁だけ。案件フォルダーは再解析点（ジャンクション・シンボリックリンク）でない実フォルダー。`TASK.json` は hub の `CaseStore.read` と同じ条件：BOM なしの UTF-8 の JSON オブジェクトで、`id` が案件と一致、`schema_version` が 1（数値の 1 だけ）、`title`・`objective`・`acceptance`・`created_at` が文字列。キーは大文字小文字まで一致し、同じキーの重複は拒否（`confirmed_by` などほかのキーは可）。
- 読み書きできるのは `.editing\owner.json` と `.editing\work-control.json` だけ。ロックは `.editing\gate`。
- 開くたびに Windows のハンドルで確かめる：再解析点でない、ファイルならリンク数1、ハンドルの最終パスが期待どおり（親の差し替え・リンクの経由を拒否）。開いている間は案件フォルダーと `.editing` を削除共有なしで保持し、名前の変更・入れ替えを防ぐ。
- 記録は200,000バイトまで。書き込みは新しい一時ファイル（`.<32桁>.tmp`）に書いて fsync してから、`.editing` のハンドルを基準にした名前の変更で公開する。失敗しても元の記録は変わらず、一時ファイルも残さない。Replace は、置き換える既存の記録も Read と同じ条件（リンク数1・再解析点でない）で確かめ、満たさなければ置き換えない。
- 公開の名前の変更が成功した時点が確定（コミット点）。その後に失敗を返すことはない（Create した owner.json のトークンを呼び出し側が捨てないため）。
- 操作中（WithLock の fn の実行中を含む）の Close は `ErrBusy` を返し、フォルダーの保持を外さない。WithLock の中でも Read・Create・Replace・Remove を使える。
- 共有違反などの一時的な競合（Windows のエラー 5・32・33）は短く再試行する：開くとき最大20ms、公開の名前の変更は合計150ms、ロックは約124ms 待って `ErrBusy`。
- Read・Create・Replace・Remove はロックを取らない。記録を変える呼び出し側が WithLock の中で行う（Python の hub と同じ）。
- Windows 以外ではビルドだけでき、すべてエラーを返す。

試験は一時フォルダーだけを使う（実データに接続しない）。ジャンクションは `mklink /J` で作る。ファイルのシンボリックリンクの試験は、権限がないと省略される。Python の `msvcrt.locking` との相互排他も確かめる（python がないと省略）。

```powershell
cd native; go test ./...
```
