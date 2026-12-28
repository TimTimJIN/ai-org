# 定期実行の順番表

2026-12-29 から ai-org の一部として開発する。移行元はローカルの ai-org-turn、基準コミットは c450ec3b763fcc5c18ed174fefe297c629c56034。ソース、試験、仕様、合成期待値を取り込み、元の履歴は旧作業コピーに保管する。SPEC.md は移行時の仕様であり、現在の任意計測は本書を参照する。テストは一時フォルダーだけで行い、testdata/golden.json は変更しない。実行設定を変更する操作は開発と分ける。

Go 1.27 の標準ライブラリだけで動作します。 `go build ./cmd/turn` で作成します。

## 設定例

以下は架空の値です。設定ファイルと `data`、`local` には絶対パスを指定します。

```json
{
 "data": "C:/example/data",
 "local": "C:/example/local",
 "root_case": "case-00000000000000000000000000000011",
 "child_case": "case-00000000000000000000000000000022",
 "codex_hold": "12345678-1234-4123-8123-123456789abc",
 "thread": "abcdef12-1234-4123-8123-123456789abc",
 "schedules": [
  {"name": "next-1", "cron": "*/5 * * * *"},
  {"name": "next-2", "cron": "2-59/5 * * * *"}
 ]
}
```

## 使用例

```powershell
.\turn.exe --config C:/example/config.json begin session1 next-1
```

最後の `next-1` は会話を開いた定期実行の名前です。省くと、設定の先頭のものとして扱います。

`GO` が返った会話は、同じ会話IDで `beat`、`limit`、`set`、`end` を使えます。例えば項目 A を担当した場合は次のように実行します。

```powershell
.\turn.exe --config C:/example/config.json beat session1
.\turn.exe --config C:/example/config.json limit session1 35 2026-12-26T14:00:00Z
.\turn.exe --config C:/example/config.json set session1 A done "確認済み"
.\turn.exe --config C:/example/config.json end session1 "試験を完了"
```

次にすることが Gemini アプリへの送信のときは、`set session1 A ready "仕様を送る" gemini` のように最後に `gemini` を付けます。アプリが閉じている間と、送れなかった後の25分間は選ばれません。

`pause` は会話IDを付けず、lease だけを PAUSED にします。停止ファイルは作りません。次の停止確認時には実際の停止・保留状況が反映されます。

`paused <会話ID> <名前>` は、その定期実行を止めたことを記録します。次にその定期実行が `begin` を実行すると、利用者が再開したとみなし、失敗の記録を空に戻します。ほかの定期実行がまだ止まっていれば `left` に残し、後で再開したときに、その間にできた停止を消さず、連絡も省きません。連絡を省くのは、すでに止まっている定期実行が、同じ種類の理由で止まったときだけです（`why`）。`cron <会話ID> <名前>` は、その定期実行の待ちの記録を消します。それぞれ、一時停止と元の時刻への戻しを済ませた後に実行します。

試験は `go test ./...`、静的検査は `go vet ./...` で実行します。保存先と判定条件は [SPEC.md](SPEC.md) を参照してください。

## 担当別の計測（P2-46、任意）

begin が GO を返した同じ会話だけで使う。主担当、実行者、段階、レビュー者、前の主担当の順に指定する。該当しないレビュー者・前担当はハイフン。前担当は引継ぎが確認できた初回だけ。例は Claude Code 主担当の仕事を Codex が実行し、検証後に Claude Code の確認を待つ場合。

    turn measure session1 "Claude Code" Codex work - -
    turn measure session1 "Claude Code" Codex verify - -
    turn measure session1 "Claude Code" Codex review_wait "Claude Code" -
    turn end session1 "確認済み"

最初の measure から次の measure または end までを一区間とする。段階は work、verify、review_wait、user_wait、maintenance、manual_stop、unclassified。手戻り区間だけ末尾に rework を付ける。実測できた区間の利用量だけ、区間を閉じる直前に turn measure session1 tokens 13 のように差分を記録する。未取得なら省略。担当名は Codex、Claude Code、Gemini、Antigravity。主担当と実行者の変更時は別の実行を開始する。計測は最大256区間。時計の逆行などで終了できない場合、原本を保全し、明示的に計測を取り消す場合だけ turn measure session1 discard を使う。

終了時に timeline-実行ID.json へ区間の配列を保存する。中断で同名の記録が残ったら同じ end を再試行する。元の終了時刻を用いた内容が完全一致する場合だけ再利用する。衝突は保全し調査する。電源断時の一括保存は保証しない。旧ログの本文や案件名は集計に渡さない。順番表のフォルダーで、終了を確認したファイルだけを対象に PowerShell 7 で集計する例を示す。

    Get-ChildItem -File -Filter 'timeline-*.json' | ForEach-Object {
        Get-Content -LiteralPath $_.FullName -Raw -Encoding utf8 | ConvertFrom-Json | ForEach-Object {
            $_ | ConvertTo-Json -Compress
        }
    } | runstats -timeline

切戻し時は計測中の実行を閉じてから measure の呼出しを止め、記録を残して旧版へ戻す。既存の begin、end と旧ログだけでも運用できる。
