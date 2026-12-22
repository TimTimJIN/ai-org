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

- 案件：`casesDir` 直下の `case-` ＋ 小文字16進32桁だけ。案件フォルダーは再解析点（ジャンクション・シンボリックリンク）でない実フォルダーで、`TASK.json` の `id` が一致すること。
- 読み書きできるのは `.editing\owner.json` と `.editing\work-control.json` だけ。ロックは `.editing\gate`。
- 開くたびに Windows のハンドルで確かめる：再解析点でない、ファイルならリンク数1、ハンドルの最終パスが期待どおり（親の差し替え・リンクの経由を拒否）。開いている間は案件フォルダーと `.editing` を削除共有なしで保持し、名前の変更・入れ替えを防ぐ。
- 記録は200,000バイトまで。書き込みは新しい一時ファイル（`.<32桁>.tmp`）に書いて fsync してから、`.editing` のハンドルを基準にした名前の変更で公開する。失敗しても元の記録は変わらず、一時ファイルも残さない。
- 共有違反などの一時的な競合（Windows のエラー 5・32・33）は短く再試行する：開くとき最大20ms、公開の名前の変更は合計150ms、ロックは約124ms 待って `ErrBusy`。
- Read・Create・Replace・Remove はロックを取らない。記録を変える呼び出し側が WithLock の中で行う（Python の hub と同じ）。
- Windows 以外ではビルドだけでき、すべてエラーを返す。

試験は一時フォルダーだけを使う（実データに接続しない）。ジャンクションは `mklink /J` で作る。ファイルのシンボリックリンクの試験は、権限がないと省略される。Python の `msvcrt.locking` との相互排他も確かめる（python がないと省略）。

```powershell
cd native; go test ./...
```
