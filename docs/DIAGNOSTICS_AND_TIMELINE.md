# 診断と稼働時間の検証

## 診断処理

Windows の doctor は依頼ごとの一時フォルダーを使い、version と read の各段階を1回だけ予約する。子プロセスを一時停止した状態で生成し、ジョブへ割り当ててから再開する。診断ジョブは親を含め同時16プロセスまで。ビルドや通常の中継にはこの上限を適用しない。別依頼や短時間に順次起動する処理の総数は制限しない。

停止確認ができない場合は後続を実行せず、隔離フォルダーと予約を残す。終了要求時刻、確認時刻、残数（負数は取得失敗）、元のエラーを照合する。時刻だけで所有者や解放を判断しない。元の処理と子の終了を確認し、編集権が残る場合は利用者確認後に基盤の recover で扱う。予約ファイルを削除して同一処理を再開しない。切戻し時は発注を止め、処理終了と排他を確認して検証済みの旧版に戻し、隔離試験を再実行する。

## 担当別の稼働時間

native で go run ./cmd/runstats -timeline を実行し、標準入力に1行1区間のJSONを渡す。集計は読み取り専用。識別子は実行元で生成して再取込時にも保持する。機密、個人名、依頼本文を入れない。

~~~json
{"Run":"sample-1","Part":0,"Lead":"Claude Code","Actor":"Codex","Reviewer":"Claude Code","Stage":"work","Start":"2026-12-28T10:00:00+09:00","End":"2026-12-28T10:01:00+09:00","Tokens":120}
{"Run":"sample-1","Part":1,"Lead":"Claude Code","Actor":"Codex","Stage":"verify","Start":"2026-12-28T10:01:00+09:00","End":"2026-12-28T10:01:40+09:00","Completed":true}
~~~

- Run は実行を通して一意。Part は0から連番。担当交代時は新しいRunの先頭に Previous（前の主担当）を記録する。同一Run内のLeadとActorは固定。担当名は Claude Code、Codex、Gemini、Antigravity。Reviewer は実行者と異なる担当のみ。
- Stage は work、verify、review_wait、user_wait、maintenance、manual_stop、unclassified。終了は開始より後の時刻を指定する。1区間は1ミリ秒以上7日以下。時刻はタイムゾーンを含むRFC 3339。区間の隙間は待ち時間と推定しない。
- Completed は最終区間のみ。Rework は手戻り区間、Tokens はその区間で取得できた値だけ。TokenSamples が0なら利用量は不明。ReviewParts はレビュー者の記録がある区間数で、独立審査の合格件数ではない。
- WallMS と Peak は work と verify のみを対象にする。担当別時間の合計とは独立。二重取込は Replays に計上し、同じ識別子で内容が異なる場合や未終了区間は失敗とする。旧形式5項目の記録は LegacyUnattributed にのみ数える。識別子がない旧行は重複排除できない。
- 出力元の更新は別工程。集計エラーや未取得を合格・ゼロ実績として扱わない。利用枠の割当や自動運転の状態を変更しない。
