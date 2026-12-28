# 仕様：定期実行の順番表（turn）の Go 版

複数の会話が同じ順番表から案件を1件ずつ受け取るための、小さなコマンド。いまは Python 版（turn.py と beat.py）が動いている。同じ入力で同じ結果になる Go 版を作る。切り替えは別の担当が行う。

Python 版のコードは、このフォルダーには置いていない。正解は `testdata/golden.json`（Python 版を合成のフォルダーで動かした記録、96場面・253手順）と、この文書。食い違うときは golden.json を正とし、STATUS.md に書く。golden.json は変更しない。

## 形

- `turn` パッケージ：`Run(cfg Config, now time.Time, args []string) (stdout string, exit int)`。時刻は引数の `now` だけを使い（ロックの古さの判定と待ち時間を除く）、日時の表示と、時差のない日時の解釈には `now` の時間帯を使う。
- `cmd/turn`：`turn --config <絶対パス> <命令> <会話ID> …`。`turn --config <絶対パス> pause` は lease を PAUSED にするだけで、`PAUSED HH:MM:SS []` のように表示する（一覧は実際の停止ファイル）。
- 設定は JSON の `data`・`local`（絶対パス）、`root_case`・`child_case`（`case-`＋16進32桁の小文字）、`codex_hold`・`thread`（UUID）。定期実行の一覧 `schedules`（`name`＝英小文字・数字・`-`、`cron`＝5項の式。1件以上、名前の重複なし。先頭は、名前のない古い記録の持ち主）。知らないキー・欠け・形の違いは、何も書かずにエラー。固定の ID やこの PC のパスをコードに書かない。設定の例は架空の値で README.md に書く。
- 順番表のフォルダー RUN は `<data>/cases/<root_case>/outputs/run`。ファイルは queue.json・turn.json・usage.json・fails.json・rest.json・runlog.jsonl・turn.break（ロック用。中身は空、削除しない）。

## 停止の確認（beat）

次の7つのどれかが存在すれば PAUSED、なければ ACTIVE。順もこのとおり。中身は読まない。
`<local>/claude-lead/STOP`、`<local>/codex-watch/<codex_hold>.hold`、`<data>/autopilot/STOP`、`<data>/autopilot/holds/<root>.json`、同 `<child>.json`、`<data>/cases/<root>/relay/STOP`、同 `<child>`。

- 「存在しない」と確かめられたときだけ、ないとみなす。切れたリンクはある、権限不足などの失敗もある（停止側）とみなす。
- 結果を `<local>/claude-lead/chat.toml` に、一時ファイルと名前の変更で書く。中身は `status = "ACTIVE"` と `target_thread_id = "<thread>"` の2行で LF。書けないときは停止として扱い、`PAUSED beat failed`。
- 子案件だけの停止では、lease は PAUSED にするが、順番表は止めずにその案件だけを飛ばす。ほかのどれかがあれば全体を止める。
- `begin` と、担当中の会話の `beat` のときだけ行う。

## 命令

- 始めに turn.break の先頭1バイトを OS のロックで押さえ、命令が終わるまで持ち続ける。取れなければ0.2秒おきに50回まで待ち、取れないと何も変えずに `WAIT 順番表が使用中`、終了コード1。ロックは持ち主のプロセスが終われば Windows が放す。古さで判断したり、ほかのプロセスが消したりしない（持ち主が長く止まっている間は、だれも入れない）。Python 版も同じバイトを使うので、同時に動いても排他になる。以前の版が残した turn.lock は無視する。
- 命令の前に、1800秒連絡のない担当を外し、その担当の定期実行の失敗として `<項目>：途中で終わった` を記録する。
- 定期実行は複数あり、同じ順番表を使う。`begin`・`cron`・`paused` は会話 ID の後に定期実行の名前を受け取る（省くと先頭）。設定にない名前なら、ロックの前に `WAIT 知らない定期実行 <名前>`（終了コード0）を返し、何も変えない。担当中の行の `task` に名前を残す。
- `begin`：全体の停止 → `PAUSE …`。fails.json の `stop` が空でない → `PAUSE 2回続けて失敗 <stop>`。利用枠の使用率が上限（70%、usage.json の `open` の時刻までは90%）以上（reset の時刻まで有効）→ `REST <reset の1分後> …`。同時に動ける数は40%未満で3、60%未満で2、それ以上で1で、埋まっていれば `REST <30分後> …`。上から順に、lead が claude（ないときも claude）、担当中の会話と case も area も重ならない、停止・保留でない、ready か「終わった autopilot」の行を1つ選ぶ。`wait` が gemini の ready の行は、Gemini アプリ（Gemini.exe）が閉じている間と、gemini.skip（送れなかったときに gemini-app.ps1 が残す）の更新から25分未満の間は、tries を増やさずに飛ばす。画面ロックは見ない。gemini.skip が新しくなく、プログラムの一覧が10秒以内に読めないときは飛ばさない。選ぶと tries を1増やし、3回目になる行は state を user に変えて飛ばす。選べず、この理由で飛ばした行があれば `REST <30分後> …`、担当中か保留でない autopilot があれば `REST <30分後> …`、なければ `PAUSE …`。
- `REST` は、その時刻まで会話を開かないという合図。rest.json の、その定期実行の名前の下に `kind`（limit か busy）と `until` を書く。自分の記録があるときの `begin`（REST と「すでに担当中」を除く）と `WAIT 順番表が使用中` は、先頭に `CRON <名前> <cron>` の行を付ける。`end` は、kind が busy のすべての定期実行について、設定の順に同じ行を付ける。元の時刻に戻したら `cron` を実行し、その名前の記録だけを消す。以前の形（1件の記録）は先頭の定期実行のものとして読む。
- fails.json は `runs`（最後の20件の `task` と `bad`。成功は空の文字列）・`stop`・`paused`・`left`・`why`（`left` と `why` は、なければ空と読む）。`why` は定期実行の名前ごとの、最後の `PAUSE` の理由の種類（出力の2番目の語）で、`begin` が `PAUSE` を返すたびに書く（再開の記録がなく、保存だけができないときは、書かずに `PAUSE` を返す）。結果を足すたび、全体の最後の2件か、その定期実行の最後の2件がどちらも失敗なら、`stop` に2件を ` / ` でつないで残す（すでにあれば変えない）。後の成功では消えない。以前の形（文字列の配列）は、先頭の定期実行の結果として読む。
- `paused`：その定期実行を止めたという合図。`paused` に名前を足し（並べ替え、重複なし）、`left` からその名前を除く。`paused` に名前のある定期実行の `begin` は、利用者が再開したということなので、`runs`・`stop`・`paused`・`why` を空に戻し、ほかの止まっている定期実行の名前（元の `paused` と `left`）を `left` に残してから進める。`left` に名前のある定期実行の `begin` は、`left` からその名前を除くだけで、後からできた `stop` は消さない。このときの `PAUSE` は `連絡済み` としない（利用者がまだ知らない停止かもしれないため）。どちらも、その `begin` がエラーなら保存しない。それ以外で、`paused` にある定期実行のどれかの `why` が今回の理由と同じときの `PAUSE` は `PAUSE 連絡済み …` とし、同じ理由の連絡を1回にする。理由が違うか分からないときは付けない。`cron` と `paused` は担当でなくても使える。
- `end`：要約が「失敗」で始まれば `<項目>：<要約の先頭80字>` を失敗として、それ以外は成功として記録する。要約が「利用枠」で始まれば、その行の tries を0にする。
- 「終わった autopilot」：since から5時間を超えた、または `<data>/cases/<case>/autopilot.jsonl` の最後の行が `event` = `end` で `at` が since 以降（文字列の比較）。
- `set` の文の後に `gemini` を付けると、その行に `wait` を残す。付けない `set` は `wait` を消す。
- `beat`・`limit`・`set`・`end` は担当中の会話だけ。表示・順序・保存の内容は golden.json のとおり。以前の形の turn.json（配列でなく1件）も読む。

## Python 版と意図して変えること

1. `PAUSED HH:MM:SS` の後の停止ファイルの一覧は、`/` 区切りのパスの JSON の配列にする（Python 版は Python の表記）。パスの集まりと順は同じ。
2. 失敗したときは `ERROR <短い理由>` の1行と終了コード1。種類の名前は合わせなくてよい。その命令では queue・turn・usage・fails・rest・runlog を1つも変えない（連絡のない担当を外す記録だけは残る）。壊れた JSON を直したり空とみなしたりしない。
3. `end` の要約と `set` の文の改行は空白1つにする（1行の記録のため）。golden の「text is kept as written」の `end` の表示・記録と `set` の文は、この点だけが違ってよい。
4. queue の行の case が `case-`＋16進32桁の小文字でないときは、壊れた queue として扱う。

## 保存の形

queue.json・turn.json・usage.json・fails.json・rest.json は字下げ1の JSON と最後の LF、UTF-8（BOM なし）、`<`・`>`・`&`・日本語をそのまま書く。一時ファイルと名前の変更で置き換える。行にある知らないキーと値は残す。キーの並びと、数の書き方（1 と 1.0）は問わない。runlog.jsonl は1行の JSON を追記するだけ。

## 試験

- golden.json の全手順を、一時フォルダーに `write`・`remove` を適用してから実行し、終了コード、標準出力、7つのファイル（`after`）を比べる。`{DATA}`・`{LOCAL}`・`{RUN}` は置き換える。末尾が `/` の名前はフォルダー。`at` は `zone_offset_seconds` の時差の時刻。`GO ` の後と JSON のファイルは意味で比べる。`{"raw": …}` は JSON でない中身。場面を飛ばさない。違いを許すのは上の4点だけで、許した場面の名前を試験に明記する。
- 加えて：同時の20個の `begin` で同じ case・area が重ならず上限を超えない。持ち主が止まっている間は入れず、終わると入れるロック。lease を書けないとき停止になる。確認できない停止ファイル（権限不足の代わりに差し替えた関数でよい）を停止とみなす。途中の失敗で元のファイルが残る。設定の誤り。
- 実際の順番表・lease・停止ファイルには触れない。試験は一時フォルダーだけを使う。
