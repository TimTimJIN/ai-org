# native（Go の部品）

ai-org の Windows 向けの Go の部品。Go の標準ライブラリだけを使う（module `ai-org/native`、Go 1.25 以上）。

## internal/casestore（P1-45）

案件1件の編集記録（`.editing` の下）を読み書きする、本番用のファイル境界。P1-46・47 の編集権管理から使用する。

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

## internal/editing（P1-46・P1-47）

Windows 用のライブラリ。呼び出し側が開いた casestore.Store を editing.New に渡す。使用版のコマンドからはまだ呼び出さない。試作にあった作業ディレクトリ依存、呼び出し側からの新規 ID 指定、異常終了の指示は製品コードに取り込んでいない。

- Acquire は編集権を作り、呼び出し側にだけトークンを返す。記録には SHA-256 ダイジェストを保存する。トークンをログに記載しない。安全なトークンファイルへの受け渡しと保存失敗時の返却は CLI 側の仕事になる。
- Verify は所有者の照合専用。短い書き込みには WithWrite を使い、ロックを取った状態でトークン、停止状態、現在の編集権での方針確認を検証する。コールバックから同じロックを再取得しない。
- View、RequestPause、AcknowledgePause、Resume、ConfirmDirection は旧版の制御記録に従う。未知の項目も保持する。返すバイト列は旧形式の拡張 JSON で、非有限数を含むことがある。取得後に方針確認が必要なら書き込み前に最新の要求 ID で ConfirmDirection を呼ぶ。
- Release は停止報告が必要な間の返却を拒否する。異常終了で OS のロックが解放されても編集権は残る。担当交代・人の判断を伴う復旧・監査履歴は P1-48。プロセス異常終了時に無条件で再取得しない。
- 信頼済みのローカル案件ルートと、同じ gate を守るクライアントが前提。実データでの旧版と新版の同時運用は行わない。

### Windows での検証

一時案件だけを使用する。CORPUS には親案件の outputs/p1-31-compat の絶対パスを指定する。files.json と corpus.jsonl は凍結した比較データでリポジトリには含めない。未指定の場合は4,437件の照合をスキップする。

```powershell
Set-Location native
$env:CORPUS = (Resolve-Path '<親案件>\outputs\p1-31-compat').Path
$env:GOTOOLCHAIN = 'local'
$env:GOPROXY = 'off'
go vet ./...
go test -count=1 -v -timeout 5m ./...
```

TestCorpusParallel では別の Store からの観測を各操作に重ね、初期状態または終了状態に一致することと busy がないことを調べる。時刻・新規 ID は正規化し、エラーは種別で比較する。TestProcessClaim は8プロセスで取得を競合させる。TestDeathUnderGate はロック保持中の異常終了後を調べる。試作の障害注入17地点と同じ範囲を保証するものではない。

Go 単独で確認するときは go test -c で各パッケージの検証用 exe を作り、Python がない環境で "-test.v" を付けて実行する。旧版との往復検査だけを別に行う場合は Python が使える端末で AI_ORG_TEST_LEGACY_HUB に信頼できる旧版の hub ディレクトリを指定し、go test -count=1 -run 'LegacyRoundTrip|WithLockExcludesPython' ./... を実行する。
