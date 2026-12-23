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

### 復旧・担当交代・レビュー用コピー・監査履歴（P1-48）

hub/case_editing.py の recover・release（complete_turn）・review・review_note と、workspace_hub.py の roles・rotate_roles に合わせた。使用版のコマンドからはまだ呼び出さない。

- Recover(claimID, agent, reason)：画面で確認した claim_id が現在の編集権と一致するときだけ、理由を `.editing\recovery-<32桁>.json`（上書きしない監査記録）に書いてから編集権を消す。古い画面の claim・別の担当の claim は拒否する。担当予定は入れ替えない。記録の名前は内容（claim_id・previous_agent・since・operator・reason）の SHA-256 の先頭16バイトで決まる。記録の後・編集権の削除前に落ちた場合は、編集権が残り、History がその記録を「未完了」と示す。同じ内容で再実行すると、既存の記録の全項目と created_at（文字列）を確かめて再利用し、記録は1件のまま。同じ名前の記録が壊れている・一致しないときは拒否し、編集権を保つ。確認理由が違う再実行は別の記録として残す。旧 Python の記録（ランダムな名前）は再利用も変更もしない。
- ReleaseTurn(token)：Release と同じ検査の後、交互で実装担当が終えたときだけ ROLES.json を入れ替える。Python と違い、入れ替えを先に行い、ROLES.json に終えた claim（`turn_claim_id`）を残してから編集権を消す。途中で落ちても編集権が残り、同じトークンで再実行すると入れ替え済みと判断して編集権だけを返すので、番の取りこぼしも二重の入れ替えも起きない。ROLES.json が読めない・保存できないときは入れ替えずに編集権を返し、その旨を返す。
- Review(token, paths)：編集権の保持者が gate を持つ間に、指定ファイルを `reviews\<32桁>.zip` にコピーする（REVIEW-MANIFEST.json に SHA-256）。対象は Python の review_source と同じ規則に加え、リンク数1・再解析点なし・最終パス一致を求める（ハードリンクは Python では通るが拒否する）。対象は書き込み共有なしで開いたままコピーするので、書き込み中のファイルは拒否し、コピー中の変更は起きない。
- ReviewNote(reviewID, agent, note)：編集権は不要。マニフェストと現在の内容を比べ、変わった・読めないファイルの数を `reviews\<レビューID>-<32桁>.json` に記録する。
- History()：復旧記録・レビュー用コピー・レビュー記録を一覧する。Python が書いた記録も同じに読む。読めない記録は Warnings に出し、変更しない。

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

## Windows の先行検証（P1-51・59・63・64・70）

この開発版は本番未接続。rc.8 と同じ案件には書き込まない。切替時には旧プロセスと自動再起動元の停止を機械的に確認し、確認不能なら切替を中止する。

- native で CORPUS と TLA_JAR に絶対パスを設定し、Go、Java、z3 が使える端末で go run ./cmd/check を実行する。固定ファイルのバイト列、7操作、直列・並行各4,437件、TLC、Z3、逆依存、規則の欠落、Go overlay を使った実操作試験を検査する。旧Pythonとの相互試験は別に実施する。
- internal/policy/contracts.json に5規則の入力と期待判定を収録。引数順は policy.go の各関数に対応する。AUTO は予定時刻と有効性の判定のみ。P1-54 で予定IDごとの重複防止とUTCの実行時刻を同一排他下で検証するまで自動実行に接続しない。
- go build -o <一時フォルダー>\ai-org.exe ./cmd/ai-org で作業コマンドをビルドできる。AI_ORG_DATA には合成した cases を含む一時フォルダーの絶対パスを指定する。start、status --json、guard、pause-ack、finish に対応。全体レポートと製品の起動経路は未移行。

### トークンの保管と中断後の扱い

新規取得は環境変数の保存先を引き継がない。Windows では本人と SYSTEM のみ許可する継承なしのアクセス制御リストを付けて新規作成し、同期して再読した後で編集権を記録する。同じ利用者によるパスの差し替えがない個人用フォルダーを使う。

1. 中断後は案件の status で保持者とトークンの有効性を確認する。有効なら同じパスで再開する。別の保持者がいる場合は開始しない。
2. 編集権がなくファイルだけが残る場合、Codex は保存先を省いて新規取得する。Claude Code は新しい会話の scratchpad を使う。別案件で有効な可能性があるため、固定パスを上書きしない。
3. 孤立ファイルの整理は全作業を止め、対象の会話と案件を特定し、該当する全案件で有効な編集権がないことを確認できたものだけを対象にする。時刻や単一案件の照合不一致だけで削除しない。出所不明なら保留する。
4. 編集権だけが残った場合は停止と承認を確認し、対応する claim_id に対する recover を使う。新しいパスで取得し直し、status で有効性を確かめる。

### 案件管理と開発拡張の先行検証（P1-50〜52）

Go 1.25 以上の Windows で native から go build -o <一時フォルダー>\ai-org.exe ./cmd/ai-org を実行する。検証時は AI_ORG_DATA、AI_ORG_CONFIG、AI_ORG_TOKEN_DIR を一時環境に限定し、空の cases を用意する。個人用の信頼できるローカル NTFS と信頼済みの作業ツリーを前提とする。試験データ以外ではまだ使わない。

- queue-draft --file、confirm-draft --draft --agent、draft-status --draft、create --file、search --query、details --case、comment --case --message、acknowledge --case --comment --agent --note、handoff --case を実装。confirm-draft は案件を一時ディレクトリに作り終えてから置換なしで公開する。強制終了で残った .draft-* と .<乱数>.tmp は案件や下書きの一覧に含めない。整理は全作成元を停止し、同じIDの確定記録と作成履歴を照合した後に行う。未確認のものは残す。
- snapshot、review-note、work-state、confirm-direction、history、recover は既存の排他処理を利用する。report は自由記述の状態欄を既定で除外する。--include-status は機密情報がないと確認した場合だけ使う。検証用の旧 verify_work と全起動経路の互換は未完了。
- dev register、dev git-guard commit/push、dev claude-guard、dev finish は先行実装。検証設定が空なら Go 版 finish は返却しない。通常権限かつ登録済みの信頼できるリポジトリだけを対象とし、子の環境変数を限定する。Windows Job で検証を起動し、子孫の終了も確認する。失敗・時間切れ・設定や HEAD の変更・未コミットがあれば権限を保持する。既存ローカルフックとの連鎖、既存の全設定・特殊パス・起動引数の互換、導入手順は切替前の確認対象。
- 旧版比較は AI_ORG_TEST_LEGACY_HUB を信頼する使用版の hub に指定して go test -count=1 -run 'LegacyCatalog|LegacyRoundTrip|LegacyAuditInterop|WithLockExcludesPython' ./... を実行する。Go 単独試験ではこの変数を外す。一時 Git の試験には PATH 上の Git が必要。

## P1-53 中継の開発版

- Go 単独で集計する場合は cmd.exe で `ai-org.exe relay usage < events.jsonl` を実行する。標準入力は UTF-8 の中継記録1件。出力は送信試行・返信の件数と文字数、入力上限停止回数、CLI が報告したトークン内訳だけ。CLI 欄のない記録の消費量は不明。キャッシュや推論分は重複し得るため加算しない。会話本文は出力しない。入力ログそのものには本文を含むので共有しない。
- 通常中継の Python 開発版で `run --max-input-chars 50000` が既定。全ラウンドの送信文に適用。履歴・ツール結果・出力や API 調査は対象外。文字数から実料金は確定できない。input_limit で拒否した1通は未送信。既送信分の実行結果を確認し、依頼を分割する。
- Go の Run は実送信未接続。呼出側は案件の中継ロックと相手先の権限を検証し、案件専用の relay ディレクトリを渡す。ReadSession は渡された候補記録のスナップショットだけを照合する。実行後の担当交代には編集権と停止状態の再検証が必要。
- PENDING、delivery_unknown、通信失敗による STOP があれば再送しない。記録が空でも未実行と判断しない。中継停止を確認し、relay-id と相手の履歴、差分、編集権、担当交代履歴を照合する。実行済みなら結果を引き継ぐ。判定不能なら停止を維持。利用者が再開を決めた場合のみ停止中に PENDING を退避し、必要なら clear-stop を実行する。編集権の復旧は別途基盤の recover を使う。

## P1-53 調査と P1-54 自動運転の開発版

- `ai-org.exe relay research` は `--mode api` を明示した場合だけ外部に送る。従量課金の可能性がある。必要な引数は `--case`、`--token-file`、`--task` または `--task-file`、作成とレビュー両方の `--author-provider`、`--author-model`、`--reviewer-provider`、`--reviewer-model`。送信対象は指定した依頼、固定の調査指示、やりとりした稿と指摘。プロバイダーは anthropic か gemini で、キーはそれぞれ ANTHROPIC_API_KEY と GEMINI_API_KEY。Gemini のみ各側の --author-key-env または --reviewer-key-env で JIN_STRATEGY_GEMINI_API_KEY も指定可能。キーそのものは引数に書かない。
- API の既定は合計8回、1回入力5万字、出力4,096トークン、HTTP 90秒、応答2 MiB。送信前の試行記録には本文を含めない。案件内 relay の稿・指摘、outputs の承認稿は本文を含む。記録は各20万バイトまで。結果不明時は PENDING と RUNNING の両方が残るため、上記手順で確認し、再開の承認後に停止状態で両方を退避する。
- `ai-org.exe autopilot tick --dry-run` はローカル時刻と開始日で候補を予測する。実行、ロックの解消、保留解除、資格情報の読み出しは行わない。旧版に加え、未登録の案件、方針再確認待ち、PENDING も除外し、壊れた記録では停止する。候補は実行許可を意味しない。候補はブランチ上のコミット済みで、未コミット・未追跡の変更がなく、Git の警告なしに読み取れるものに限る。選択後にブランチ・HEAD・差分を再確認し、変化や読取失敗があれば `git_changed` で拒否する。`GIT_DIR` など Git の参照先を変える環境変数がある場合、環境変数で `credential.*`・`http.*` 以外の Git 設定が渡された場合、`core.worktree` などで Git の作業ツリーのルートが対象と一致しない場合（親や、リポジトリ内のサブフォルダーの指定を含む）も、案件照合・選択・再確認で拒否する。無視対象のファイルと、assume-unchanged・skip-worktree で隠した変更は検出しない。実行経路の接続時は、起動の直前に同じ確認と停止状態の再検査を行う。
- `ai-org.exe autopilot doctor` は同梱 CLI のバージョン確認のみ。`--live` は利用枠を消費し得る。CLI ごとに別の一時フォルダーで合成ファイルを読み取らせる。各1回、最大5分。保存済み長期トークンは読み込まず、ログイン中の CLI を使う。実案件の作業、タスク登録、保留解除は行わない。Go での夜間自動実行はまだ有効にしていない。
## 変更の影響と測定（P1-68・69・72）

以下は native 直下で実行する。比較データを含める場合は上記の CORPUS を指定する。

- `go run ./cmd/impact extensions/autopilot/queue.go` は指定した全変更ファイルの所有パッケージ、通常・テストの逆依存、ルート境界試験を実行する。ファイル名は native 相対。無指定、未知、削除、非Go、対象外のOS、依存解析失敗は全件。現在のビルド構成のみを扱う。ビルドタグ、生成物、動的依存を伴う変更では必ず引数なしで実行する。これらの判別は自動ではない。公開前には従来の `go run ./cmd/check` で全件確認する。
- `go run ./cmd/measure` は一時領域のキュー判定1,000回に意図的な再試行50回・失敗10回を含める。判定への時刻入力は固定し、実際の経過時間の95・99百分位をナノ秒で出す。割当累計差と終了時ヒープはバイト単位。実運用の障害率や性能合否には使わない。エラーとパスは集計結果に含めない。
- `go run ./cmd/complexity cmd/complexity/baseline.json` は Go のソースを構文解析し、パッケージ単位でファイル数・関数数・分岐数・関数内最大値・import 記述数の増加を検知すると終了コード1で要確認とする。テスト・vendor・testdata を除く。関数内最大値は1に if、for、range、非default節、論理積・論理和を加えた値。関数リテラルも別に数える。新規パッケージも要確認。引数なしで現在値を出力し、基準変更は差分を確認してから行う。

## 知識記録の互換性（P1-57）

`internal/knowledge` はメモリ上で記録形式を検証し、Markdown、索引、引継ぎ文を生成する。非公開が混在する案件は共有用の引継ぎ文を作成できない。訂正前の記録を残し、信頼状態を未確認に固定する。レコードは12,000文字、引継ぎ文は32,000文字以内。重複した最上位キーを拒否する。

`go test ./internal/knowledge` で境界値を確認する。リポジトリ直下の `python -B tools/experiments/knowledge_fixture.py <使用版のhub>` は一時領域に合成記録5種類6件を生成し、固定時刻で使用版の出力と照合する。引継ぎ文のハッシュ対象は順序を保った配列の UTF-8 表現（空白2字の字下げ、LF）。任意の追加数値フィールドの表記差、実データ互換性は未検証。

`knowledge.Records` と `knowledge.Add` は信頼済みの既存ルート内の records を読み書きする。Go の追加処理は専用ファイルの排他オープンで参照・訂正の照合から新規保存までを直列化する。既存 ID は上書きしない。提案には根拠の参照が必要で、保存しても実行の承認にはならない。保存時にメタデータを加えた後も文字数を検証する。

比較試験では使用版で作成した6件を読み、Go で提案を追加し、両版で再読して使用版から訂正する。Go 同士の8並列・4プロセスの競合は `go test -count=10 ./internal/knowledge` で確認する。使用版の Python は同じ排他制御を使わないため、両版から同じ原記録を同時に訂正する運用は未検証。

`knowledge.Export` は記録を読み、Markdown と INDEX.md を一時フォルダーに書き込んでからフォルダー単位で公開する。出力先には、信頼済みの既存の親フォルダー配下にある新しい絶対パスを指定する。既存の出力先や、Windows で INDEX.md と衝突する記録 ID の index は拒否する。再生成するときは別の新規フォルダーを選ぶ。

`go test -run TestKnowledgeExport ./internal/knowledge` で再生成・8並列・既存編集の保護と異常系を確認する。上記の比較試験では使用版の出力と Go による2回の書き出しでファイル名と全バイトを照合する。

開発CLIでは `ai-org knowledge --store <既存の絶対パス>` に続けて
`add <JSONファイル>`、`seed <JSON配列ファイル>`、`export <新規の絶対パス>`、
`handoff <案件名> [--for-sharing]` を指定する。保存先省略時は設定先の data/knowledge を使う。
add と seed の入力は最大8 MiB。seed では参照先を先に並べ、既存IDは内容を比較せず飛ばす。
新規IDの重複や参照不備は書き込み前に検出する。公開は1件単位で、I/O障害時は保存済みの
内容を確認してから再実行する。旧版固有の初期データは実行ファイルに含めない。

旧版の固定初期値が必要な場合だけ、移行時にリポジトリ直下から
`python -B tools/experiments/convert_seed.py <旧seed_knowledge.py> <非公開の新規JSONパス>`
で変換する。対象は旧版のトップレベルの base と items のリテラル定義に限る。入力を実行せず、
後続の加工処理は再現しない。出力は実データとしてローカルに保管し、リポジトリには含めない。
複製上で件数と内容を確認してから使用する。変換後の seed に Python は不要。
`python -B tools/experiments/seed_fixture.py <使用版のhubディレクトリ>` は
合成4件を使い、登録済み0〜4件の各状態からの再開と既存ファイル保持を検証する。

帳票の比較は Windows でリポジトリ直下から
`python -B tools/experiments/report_fixture.py <使用版のhubディレクトリ>` を実行する。
一時領域の合成案件で Go の snapshot を旧版の review_note から読み、report の既定表示、
状態欄あり、再生成、既定表示への復帰の順に見出し日時を除いた全文を比較する。
添付の相対パスは原文どおりで、帳票と一緒に添付本体を転送する機能はない。
Go 版は安全のため、セル内の山括弧のエスケープと長い文字列の保守的な伏せ字処理を維持する。

## Windows 案件一覧（P1-58 開発中）

開発版の `ai-org desktop` は設定済みの保存先を読み、Windows 標準の一覧で
プロジェクト、案件、タスクを表示する。一覧は通常1.5秒ごとにバックグラウンドで読み直す。最小化中は定期読取を始めない。読み込み中の手動更新は次の1回にまとめる。
取得失敗時には前回の一覧が残る。復旧後に更新してから状態を判断すること。
「コメントを書く」で選択中の案件を固定し、保存または明示的な破棄まで一覧の更新を保留する。保存時にAIへの自動送信は行わない。入力はメモリ上だけにあり、異常終了時の復元はできない。保存エラー時は既に登録されていないか確認する。
案件を選ぶと右側に進捗・目的・完了条件・コメントが表示される。Tab で詳細欄へ移り、必要な文章を選択できる。使用版の起動方法は変更していない。案件を選び「停止を要求」を押すと、その案件に停止要求を保存する。即時通知や強制停止は行わない。担当者の応答待ちは「停止要求中」、応答済みまたは担当者不在は「停止中」と表示する。停止中は「再開方針」で入力を開き、「保存して再開」でその停止要求に限って再開する。空欄では直前の方針を引き継ぐ。停止要求が入れ替わった場合は入力を控え、一覧から最新の状態を確認する。復旧の画面は未接続。

## MCPの非同期処理（P1-56）

`ResearchWorker.ServeFixtures` は一時領域の合成データ専用。呼び出し側で goroutine を起動し、終了時は context を取り消して戻りを待つ。調査を1件ずつ処理し、空のときだけ通知または指定した正の間隔まで待つ。通知チャネルを閉じてもタイマーで再確認する。基盤エラーは呼び出し側へ返す。PC操作は対象外。

Windows で `go test -count=10 -run TestServeFixtures ./extensions/mcp` を実行し、同一キーの再要求、追加投入、起動前のキャンセルと再開を確認する。

PC依頼の8操作を入力解析する。予約デバイス名やパスを含む添付名、重複キー、孤立サロゲート、指示文内のエスケープされたNULも拒否する。解析結果に実行権はない。表のセルには文字列だけを受け付ける。

- Go単独で `go test -run TestPC ./extensions/mcp` を実行する。
- 比較試験ではリポジトリ直下から旧版のMCP用Pythonで `python -B tools/experiments/mcp_pc_fixture.py <使用版のextensions/mcp>` を実行する。合成408件の受理・拒否と変換内容を照合する。添付なしと空配列は同一とする。

PC依頼の受付は一時領域の合成試験に限定し、RPCには公開しない。依頼ごとの承認を別入力として渡す。プロジェクト、操作、依頼内容、依頼元、停止世代、有効期限を確認し、受付番号・ジョブ・承認との対応・監査イベントを同一トランザクションで保存する。調査ワーカーはPC依頼を取得しない。

`go test -count=10 -run TestPCQueue ./extensions/mcp` で並列再送、承認不一致、案件競合、保存失敗と停止時の取消を確認する。合成ワーカーは指定した受付番号だけを対象に、実行前と処理中の確認地点で依頼と承認を再照合する。実行前に照合できない場合は未処理のまま返し、自動再試行しない。実行中の取消・一時停止は次の確認地点で処理を止める。停止後は新しい依頼と再開後の承認が必要。

`go test -count=10 -run TestPCRun ./extensions/mcp` で8並列取得、完了後の再実行防止、本文消去、承認取消、停止と再開を確認する。実機操作や障害後のPCジョブ自動復旧は行わない。

資料は案件内の `pc-input/<操作名>` 直下から指定順に最大5件、合計24,000バイトまで読み込む。UTF-8の先頭BOMは除去し、NUL・不正な文字列・リンク・領域外への参照を拒否する。添付時は整形後の資料一覧の SHA-256 と合成承認の値を照合し、同じメモリ上の内容を模擬処理に渡す。実際の承認画面とは未接続。

Windows で `go test -v -run TestPCMaterial ./extensions/mcp` を実行する。シンボリックリンクを作成できない環境ではリンク試験がスキップされるため、結果を確認する。

開発依頼の合成試験では、生成器の代わりに固定応答を渡す。実装案とテストは自動実行・適用せず、最大10万文字の回答を `outputs/<codex または claude_code>-<受付番号>.md` に新規保存する。資料と依頼の確認後、登録直前にも依頼と承認を照合する。保存後に監査登録が失敗した場合はローカル証跡が残る。登録は失敗し、同名への再保存は拒否する。

`go test -count=10 -run TestPCDevelopment ./extensions/mcp` で文字数上限、内容、出力先、競合、停止、承認取消、監査失敗を確認する。

Excel 依頼は Go 標準ライブラリだけで `outputs/excel-<受付番号>.xlsx` を生成する。セルは全て文字列とし、数式や外部リンクを作らない。登録前に依頼から再生成した内容と照合する。

`go test -run TestPCSpreadsheet ./extensions/mcp` で登録と改変拒否を確認する。比較時だけリポジトリ直下から旧版の MCP 用 Python で `python -B tools/experiments/mcp_sheet_fixture.py <使用版のextensions/mcp>` を実行する。比較対象は合成6冊のセル値、シート名、行高、列幅、固定行、グリッド線、フィルター範囲。Excel アプリでの描画は未確認。

PowerPoint 依頼では Go 標準ライブラリで最大20枚の `outputs/powerpoint-<受付番号>.pptx` を生成する。空白レイアウトにページ番号、タイトル、本文を配置し、登録前に再生成したバイト列と照合する。

`go test -run TestPCSlides ./extensions/mcp` で合成案件への登録・改変拒否を確認する。比較時だけリポジトリ直下から使用版の MCP 用 Python で `python -B tools/experiments/mcp_slide_fixture.py <使用版のextensions/mcp>` を実行する。3冊24枚でスライド寸法、テキスト、配置、折り返し、フォント設定を読み戻して比較する。PowerPoint アプリでの描画は未確認。

閲覧と調査アプリは外部通信のない合成試験に限定する。閲覧の入力は1件の模擬応答で、許可済みの URL への GET、HTML 文書、転送なし、最終 URL 一致を要求し、本文は先頭3万文字まで保存する。調査の固定回答は個別の識別子と完了印で照合し、2件目の処理前にも停止を確認する。実際のブラウザー操作、アプリ起動、送受信は未実装。

`go test -run "TestPC(Browser|App)" ./extensions/mcp` で拒否条件と4操作の成果物登録を確認する。比較時だけリポジトリ直下から使用版の MCP 用 Python で `python -B tools/experiments/mcp_desktop_fixture.py <使用版のextensions/mcp>` を実行する。比較対象は閲覧3件・調査3件の合成テキスト。

異常終了時の合成試験は `go test -count=10 -run TestPCRestart ./extensions/mcp` で実行する。停止中の隔離環境で実行中だった PC ジョブだけを対象に、終了証跡がなければ中断として扱う。完了の証跡は登録済み成果物の名前・サイズ・ハッシュを照合する。復旧対象が1,000件を超える場合、証跡や成果物に不整合がある場合、監査記録に失敗した場合は全件を更新せずに返す。

復旧はジョブの状態だけを確定し、依頼本文を消去する。待機中のジョブ、終了証跡、編集権には触れない。再実行や孤立した編集権の自動解除は行わない。実際のブラウザーやモデルの起動、本番サーバーへの接続はこの試験に含めない。

## MCPのオフライン互換試験（P1-55）

Windows版の `extensions/mcp` はOSのwinsqlite3.dllを使う。信頼できる一時フォルダーの state.sqlite3 だけを対象とし、get_job と get_registration は読み取り専用で開く。クライアント入力から Principal を作らない。検証済みの主体を受け取るための型であり、呼び出し元が認証を行う。監査付き照会と監査保守は合成DBに書き込む。運用サーバーには未接続。

- native 直下で `go test -count=1 ./extensions/mcp` を実行する。合成DBの作成もGoで行う。1行の結果は1MiBまで。排他ロック時の待ち設定1.5秒は処理全体の期限ではない。
- 旧版との比較だけはリポジトリのルートで `python -B tools/experiments/mcp_fixture.py .` を実行する。旧ストレージで一時DBを生成し、Goを別プロセスで呼び出す。再接続、排他ロック、未チェックポイントWALの状態で検証し、読み取り時のDBとジャーナルの不変性を確認する。続いて監査の追記、競合、サンプリング、分割を検証する。共有メモリは比較対象外。実データを指定しない。

`OfflineAccess.Verify` は隔離した rc.11 形式の一時DBを読み取り専用で開き、通常の5権限の範囲で呼び出し元を判定する。PC 操作には対応しない。Go 単体の確認は `go test -run 'TestOfflineAccess|TestSyntheticJSONRecord' ./extensions/mcp`。旧版との比較時だけ、現在のプロセスで AI_ORG_MCP_PYTHON に旧版用 Python の絶対パス、AI_ORG_TEST_LEGACY_MCP に信頼済み旧版の extensions/mcp の絶対パスを指定し、`go test -count=1 -v -run '^TestLegacyAccessFixture$' ./extensions/mcp` を実行する。後者の変数が未指定なら比較試験はスキップする。旧版で合成データを発行し、Go 側の HTTP 処理で一覧取得まで確認する。実データや運用設定は使用しない。

失効の隔離試験は `go test -run 'TestOfflineRevokeFamily|TestOfflineClientRollback' ./extensions/mcp` で実行する。RevokeFamily は指定したクライアント内の同じ系列だけを対象にする。RevokeClient はローカル保守用で、対象の待機ジョブの取消と本文消去、実行権の削除、監査を同一トランザクションで処理する。実行中ジョブの状態は変えない。どちらも公開ツールとして登録しない。旧版比較では Go 側で失効後に旧版から同じ一時DBを再度開き、失効を確認する。

`go test -run 'TestRotate|TestPairTransaction' ./extensions/mcp` で隔離DB上の更新を確認する。同時に同じ更新要求が来た場合は、最初の処理で更新し、次の処理で再利用を検出して同じ系列を失効させる。二つ目の書き込みが失敗したときは全体を取り消す。旧版比較では旧版から Go へ渡した合成データを更新し、旧版で読み直してから失効させる。対象は通常権限のみ。公開エンドポイントは追加しない。

`go test -run 'TestCodeExchange|TestSingleConsumer' ./extensions/mcp` は一回限りの引き渡しについて、条件不一致の拒否、監査保存失敗時の取り消し、並行実行を確認する。上記の旧版比較用環境変数を設定した状態で `go test -count=1 -v -run '^TestLegacyCodeExchange$' ./extensions/mcp` を実行すると、一時DBで旧版の承認前・承認後を比較し、Go で交換して旧版で読み直す。操作は合成データに限定し、実ユーザーの承認は行わない。

`go test -run 'TestConsent|TestCapacitySnapshot' ./extensions/mcp` は Go 単体で申請・ローカル承認・引き渡し・交換・照合を確認する。承認処理は HTTP に公開しない。合成試験用の一時DBに限り、申請の期限を5分、引き渡し後の交換期限を60秒とする。未完了の申請は同一の送信元で8件、全体で100件まで。これらは接続申請に関する制限で、自動推進の実行回数には影響しない。

`mcp-offline.exe --fixture <一時フォルダー> pending` は期限内の接続申請と下書きの受付記録を同じ読み取り専用トランザクションで取得する。接続申請は pending と approved の両方を含み、承認のための照合値や状態引き渡し用のデータは出力しない。受付記録は確定済みでも残るため、未確定件数は `check-bindings` の pending を参照する。入力の不整合時は一覧の一部だけを返さず、終了コード1とする。

旧版比較用の環境変数を設定して `go test -count=1 -v -run 'TestLegacyPending|TestLegacyCodeExchange' ./extensions/mcp` を実行すると、Go の申請を旧版で、旧版の申請を Go で承認し、Go での交換を確認できる。どちらも一時DB上の合成申請だけを対象とする。

合成プロジェクトの管理試験は `go test -run TestLocalManage ./cmd/mcp-offline ./extensions/mcp` で実行する。以下は `mcp-offline.exe --fixture <一時フォルダー>` の後に指定する。対象プロジェクトは synthetic に固定している。

- `show-draft synthetic <下書きID>` で下書き内容と accept_digest を表示する。
- `confirm-case synthetic <下書きID> <確認したaccept_digest>` は内容が一致した時だけ、その時点で読み取った内容から案件を作成する。変更があれば再表示して内容を確認する。
- `bind-case synthetic <案件ID>` は既存案件を紐付ける。別プロジェクトに属する案件や下書きは拒否する。監査保存に失敗した場合、作成済みの案件フォルダーが残ることがある。check-bindings で状態を調べ、同じ下書きを再確認してから再試行する。

- `publish synthetic <案件ID> <ファイル名>` は案件の outputs にある合成成果物を一時DBに登録する。外部への送信は行わない。同じ内容の再登録では同一の ID が返る。

### 隔離した中継経路の停止・再起動試験

Windows の native 直下で `go test -count=10 -run 'TestIsolatedTunnelRestart|TestLocalManageCLI' ./extensions/mcp ./cmd/mcp-offline` を実行する。テストは一時DBとループバック専用の HTTP サーバーを作り、その手前に一時 TLS リバースプロキシを置く。

1. Origin が異なる要求の 403 と、許可された登録の成功を確認する。
2. 転送先だけを停止して 502 を確認する。次に中継も停止し、同じ経路に接続できないことを確かめる。
3. 一時DBを維持して両方を作り直す。同じキーと内容で再送し、同一の応答と下書き1件を確認する。各回の監査は拒否・受付開始・成功を2巡分、計6件照合する。

検証範囲はローカルの TLS 転送と再起動まで。外部トンネル事業者の接続、公開 DNS、常駐サービスの切り替え、実際の利用者による同意は未検証。配布 ZIP は隔離検証用で、常駐サーバーを含まない。

### Windows用の独立配布試験

1. Windows の native 直下で `go run ./cmd/mcp-package` を実行する。出力 JSON の archive は一時フォルダーの ZIP、sha256 は ZIP 全体、binary_sha256 は実行ファイルの SHA-256。配布対象はオフライン検証用の EXE・README.txt・SHA256SUMS の3点。設定や DB は含めない。
2. 作成時に ZIP 内の実行ファイルをビルド直後の値と照合する。空の PATH と専用 TEMP で一覧11種、合成試験、別プロセスでの監査9件の再読込を確認する。失敗した場合は配布しない。
3. 別の場所で動かす前に `Get-FileHash -LiteralPath <ZIPのパス>` の結果を信頼できる作成記録と照合する。新しいフォルダーへ展開し、EXE も同様に照合してから `.\mcp-offline.exe self-test` を実行する。出力の fixture は一時データの場所。署名・本番切替・公開トンネルの起動は行わない。Windows の winsqlite3.dll が必要。

### Windowsの隔離確認コマンド

Windowsで native 直下から `go run ./cmd/mcp-offline tool-contracts` を実行すると標準11ツールの名前・入力スキーマ・操作属性をJSONで出力する。PC操作は含まない。Goの CallTool は呼び出し元を別引数で受け取り、引数JSONの重複キーや未定義項目を拒否する。サーバーは起動しない。旧版の宣言との比較にはリポジトリ直下で `python -B tools/experiments/mcp_contract_fixture.py . <旧版ルート>` を使う。

`ResearchQueue.OfflineSession` は検証済みの呼び出し元ごとに生成し、`Handle` に JSON-RPC を1通ずつ渡す。対象は MCP 2025-06-18 の initialize、notifications/initialized、ping、tools/list、tools/call。通知は応答なし。1通128 KiB、ツール引数64 KiBまで。バッチ・ページング・通信層は扱わない。一時DBでの確認は `go test -run 'TestRPC|TestContract' ./extensions/mcp`。

隔離した双方向ストリームの試験には `go test -run TestOffline ./extensions/mcp` を使う。`ResearchQueue.ServeOffline` は接続ごとに初期化を要求し、LF または CRLF で終わる JSON を順番に処理する。改行を除く128 KiB超の行や改行前の切断はエラーで終了する。渡すストリームは Close で読み書きを中断できるものに限る。接続単位の context 取消は通信を閉じるが、確定済みの登録は残る。応答が届かなかった場合は再初期化後に同一の request_key と同一内容で再送する。JSON-RPC の id は応答の対応付けに使う。

プロセスをまたぐ再送と復旧は `go test -count=10 -run '^TestMCPProcessRecovery$' ./extensions/mcp` で検証する。各回で一時DBを用意し、下書き登録・案件確定の各操作について、ファイル作成後の未コミット時とコミット後の応答送信前に専用子プロセスを強制終了する。前者は内部の書き込み処理を直接呼び、後者はパイプ経由で呼び出す。確定途中の `published_unbound` は同じ下書きIDでの再送後に解消することを確認する。各操作をさらに4プロセスから並行再送する。監査はコミット済みの要求各5回の開始・成功で計20件。電源断や異なる内容での復旧はこの試験の対象外。

HTTP は `go test -count=10 -run '^TestHTTP' ./extensions/mcp` で隔離確認する。TestHTTPProxy はループバックの一時 TLS リバースプロキシからローカル HTTP サーバーへ Host と Origin を保って転送する。リクエストごとに試験用の検証器で呼び出し元を判定する。初期化と再送を確認し、終了時に両サーバーを閉じる。外部トンネルや公開 DNS は使わない。

`OfflineHTTP` の対象はステートレスな POST /mcp と JSON 応答。本文は64 KiBまで、同一枠の読み込みは同時4件まで、1分あたりの受付は検証済みクライアントごとに120件、未検証全体で60件。HTTP のテスト用ハンドラーを単体で公開しない。実際の OAuth と公開経路はこの試験の範囲外。

HTTP 拒否はハンドラーごとに同じステータスの最初の1件を記録し、60秒未満の重複を抑える。401 は `http.auth`、他の拒否は `http.reject` とし、送信元・入力内容は監査に含めない。監査保存に失敗したら 503 を返し、次回も記録を試みる。ハンドラーの再作成で抑制期間はリセットされ、記録済みの履歴は残る。監査件数は拒否の総数を表さない。

Pythonを使わずに一連の動作を確認するには、Windowsで native 直下から `go run ./cmd/mcp-offline self-test` を実行する。ビルド済みなら `mcp-offline.exe self-test` だけでよい。OSの一時フォルダーに新しい合成DBを作り、下書き受付・確定・調査受付・模擬報告の登録・履歴9件の退避と検証を行う。外部モデルや本番サービスには接続しない。

空の合成DBを作る場合は `new-fixture` を使う。どちらも既存の保存先を引数に取らない。出力された `fixture` のパスは `mcp-offline.exe --fixture DIR status` などで再利用できる。手動実行した合成フォルダーは試験後も残る。旧版との比較にはリポジトリ直下で `python -B tools/experiments/mcp_init_fixture.py . <信頼済み旧版のルート>` を使う。

リポジトリのルートで `python -B tools/experiments/mcp_offline_fixture.py .` を実行する。専用の一時フォルダーに合成DBを作り、Go製の `mcp-offline.exe` をビルドし、各操作を別プロセスで確認する。実行ファイル自体にPythonは不要。実データや本番設定は渡さない。

- `status` は複数プロジェクトを横断して最新30件と監査の要約を返す。URLは試験用の固定値。外部に公開しない。
- `verify-audit` は分割済みファイルとDB内の連続性を照合する。
- `check-bindings` は停止中の合成コピーで、受付記録のある下書きを点検する。通常受付と確定済みは件数、異常はプロジェクトと下書きID、状態を返す。1万件超や履歴破損では結果を出さず失敗する。DBに受付記録のないファイルは対象外。
  - `published_unbound` は下書きと一致する案件が公開済みで、DBに紐付けがない状態。元の確定依頼と所有者を確認し、同じプロジェクトと下書きIDで確定処理を再試行してから再点検する。
  - `review` は所有者の競合、内容の不一致、ファイルの不足などをまとめた要確認状態。再試行を保留して元の受付記録・下書き・案件を照合する。点検コマンドは自動修復や削除を行わない。
- `check-jobs` は停止中の合成コピーで、調査ジョブ最大1万件を現行・退避済みの監査履歴、終了証跡、`outputs/research-<ジョブID>.md` と照合する。出力は対象範囲と確認件数、指摘ごとのジョブID・理由のみ。履歴破損時は部分結果を返さない。DBに存在しないジョブや別名の報告、PC操作は対象外。
  - `missing_finish` は開始後に終了監査がない状態。終了証跡で復元した場合も該当する。`missing_history` と `audit_conflict` は履歴の欠落や状態との矛盾を示す。
  - `inspect_claim` や `pending_recovery` は編集権・実行状態と終了証跡を照合する。証跡破損・不一致の場合は復旧を保留する。
  - `unregistered_output` は未登録のローカル報告、`artifact_mismatch` は登録情報と実ファイルを照合できない状態。担当者が確認するまで削除・再送・公開を行わない。
- `archive-audit` は server.lock の先頭1バイトを排他取得し、未分割の監査を退避する。物理圧縮や未参照ファイルの削除は行わない。

共通引数は `--fixture 一時フォルダーの絶対パス 操作名`。成功時は標準出力にJSONを返す。入力の形式違反は終了値2、対象外のフォルダーやロック競合、検証失敗は終了値1。合成データの識別印は誤操作の防止に使う。信頼できない場所での実行や並行するファイル差し替えには対応しない。

### 照会サービスの互換試験

Go の `Store.CallRead` は検証済みの呼び出し元情報と照会引数を別々に受け取る。対応操作は `get_job` と `get_registration`。引数は UTF-8 JSON の単一オブジェクトで最大4,096バイト。文字列の `project_id` と、操作に応じて `job_id` または `draft_id` を指定する。重複、余分なキー、型違いは照会前に拒否する。試行を先に記録し、読取と結果の監査は同じトランザクションで行う。ネットワークには公開しない。

`CaseService.CallRead` は上記2操作に加え、`list_cases`（project_id のみ）と `get_progress`（project_id と case_id）に対応する。呼び出し側が信頼済みの案件ルートとプロジェクト別共有設定を渡す。DBに紐付いた案件だけを対象に、一覧はID順に200件、進捗は最新20ジョブまで返す。STATUS本文は既定で非公開。共有時は先頭16,000文字に制限する。非共有時の方針は同一プロジェクト用の接頭辞がある場合だけ返す。

成果物の照会は `artifacts:read` が必要。`list_artifacts` は案件IDで登録済みの成果物を200件まで返す。`get_artifact` はプロジェクトID・成果物ID・任意の整数offsetを受け取り、8MiB以下のファイルについてサイズとSHA-256を照合する。取得単位は48,000バイト。終端の next_offset は null。ファイルを読む間はDBの書込ロックを保持せず、監査結果を確定する前に登録情報を再確認する。実ファイルのパスや名前は入力として受け付けない。

`CaseService.PublishLocal` は合成DB内にローカル担当者として成果物を登録する。引数はプロジェクトID、案件ID、outputs 直下のファイル名。登録情報の更新と監査記録を一緒に確定する。同名・同内容なら既存IDを返し、内容が変われば旧IDを置き換える。処理中は対象ファイルのハンドルを保持する。照会用の `CallRead` からは呼び出せない。ネットワークへの送信は行わない。

`CaseService.Register` は隔離環境で下書きを受け付ける。旧版と同じ入力から同じ下書きIDを作り、ファイル作成後にDBがロールバックされた場合は、内容が一致するファイルを再利用する。登録の成功記録と応答は同じトランザクションで保存する。登録だけでは案件を確定せず、作業も開始しない。公開経路には未接続。

`CaseService.Confirm` は同じプロジェクトが登録した下書きだけを確定する。案件フォルダー公開後にDBが巻き戻った場合は同じ下書きIDで再試行する。未紐付けの案件は元の下書きと照合してから紐付けるため、元の下書きが消失した場合や内容が違う場合は手動確認が必要。確定操作は作業を開始しない。

`CaseService.Pause` と `Resume` は隔離した案件に対する制御操作。停止時は同じプロジェクト・案件の待機中ジョブだけを取り消し、再開時も復元しない。送信済みの処理が継続する場合がある。既存のローカル停止を遠隔から解除する権限は付与しない。

ファイルとDBの更新は同時に確定できない。障害時は停止・再開の成否を応答だけで判断せず、最新の案件状態、停止要求ID、担当者の停止報告、待機中ジョブ、監査をローカルで照合する。停止だけが残ったときは、利用者が再開を判断した場合に限り、現行の停止要求IDと方針を使い通常のローカル再開手順を行う。古いIDでの再試行やDBへの手動追記はしない。再開後に方針確認が必要な場合は確認を終えてから作業する。

`ResearchQueue.Request` は隔離したDBで調査依頼を受け付ける。実行ワーカーやモデルは起動しない。ローカルで有効かつプロジェクトに許可した調査プロファイルを使い、停止中・編集中の案件への新規受付を拒否する。同じキーと入力の再送には初回の受付結果を返す。現在の状態はジョブ照会で確認する。

待機枠は全体50件、プロジェクト10件。プロジェクトの直近24時間の受付は既定20件。これらはMCP調査受付の制限で、Codex自動推進の回数や時間には適用しない。実行側は開始直前に停止要求IDと権限を再確認する必要がある。

`ResearchWorker.ClaimNext` は停止中の合成DBで待機中の調査ジョブを1件取得する。対象のプロジェクト・依頼者・プロファイル・案件の編集状態と停止要求IDを照合する。実行中への遷移だけを試すため、取得したIDだけで外部処理を開始しない。PC操作ジョブは対象外。

`Store.RestartResearch` は同じサーバーロックを取得して再起動時の状態を復元する。終了記録がなければ中断として残す。異常な終了記録がある場合は更新を取り消し、元の記録を保持する。自動再送や案件の編集権の回収は行わない。両操作はそれぞれ単独で試験できる。

`ResearchWorker.RunFixture` は一時フォルダー内で合成データの印が付いたDBと案件だけを対象に、取得から終了記録までサーバーロックを保持する。案件の編集権を取得し、模擬処理には依頼本文と中止確認の手段だけを渡す。利用者による停止、編集権、停止要求ID、利用権を処理前後と模擬処理からの確認時に点検する。確認を呼ばない処理の即時停止は保証しない。

終了時は必要なら停止を報告して編集権を返す。プロセス強制終了時は元の編集権を残す。実案件で同様の事故が起きた場合は、実行プロセスが残っていないことと処理結果を確認し、利用者の承認を得てから基盤の復旧手順を使う。模擬完了は外部処理の実行や成果物の公開を意味しない。

模擬処理の終了時は編集権と書き込み可否を確認し、案件の STATUS.md 冒頭にある管理対象の見出しだけを更新する。停止時は書き込まない。元の本文を保持できない場合は手動確認の対象にする。

終了処理のDB更新に失敗した場合は、`terminal-<ジョブID>.json` を上書きせずに保存し、成功応答を返さない。再起動時は実行中の行だけを照合する。復元後の状態が完了でも、元のトランザクションで取り消された `job.finish` は監査に残らない。終了証跡とジョブ状態、監査履歴を照合し、証跡の衝突や破損時には自動再送せず、担当者が確認する。

`ResearchWorker.RunReportFixture` は合成試験用の承認済みMarkdownを `outputs/research-<ジョブID>.md` に新規作成する。編集権と停止状態を確認して案件のロックを保持し、ファイルを読み戻して内容を照合後、成果物の登録と公開の監査記録を同じDBトランザクションで確定する。合成DBで旧版から取得できる状態までを試験し、実際の外部送信は行わない。

登録に失敗するとローカルに未登録ファイルが残る場合がある。自動削除や上書きは行わず、担当者がジョブID・登録情報・監査履歴・ファイル内容を照合する。登録確定後に停止や後処理エラーが発生した場合は、公開済みの可能性を示すため `completed_cleanup_required` とする。

比較時はMCP依存関係を導入したPythonから、リポジトリ直下で `python -B tools/experiments/mcp_service_fixture.py . <信頼済み旧版のルート>` を実行する。旧版のサービスとGo版に一時DBを個別に用意し、応答と監査順を比較する。時刻とハッシュは両者で異なるので各履歴を個別に検証する。実設定や本番DBは使用しない。
