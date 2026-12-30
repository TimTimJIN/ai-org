# Windows で検証済みのタグを反映する

P1-93〜100。自動推進の起動や設定の変更は行わない。開発リポジトリのルートで、信頼するローカルのマニフェストを指定して実行する。Git と Go が必要。rc.12 以前へ戻すときだけ Python も使う。事前に切替承認を取得し、タスクの状態と実行中プロセスを確認する。全利用者の作業を止め、編集権を返してから apply する。

- plan は現在版、候補、コミット差、変更規模と保護版・整理候補を JSON 表示する。Preserve には共通フックなどが直接参照する版も指定する。.keep のある版は保護する。削除しない。
- prepare は承認されたタグを独立 clone し、Go で再ビルドしたファイルの一致を確認して配置する。既存の同名フォルダーは上書きしない。失敗した一時配置は調査のため残す。
- apply は prepare を含む。編集権と稼働ロックを確認し、ai-org-home.txt を置換する。前後でタグと HEAD、Git 状態、バイナリの SHA-256、ai-org.exe の3つのヘルプを確認する（Go のヘルプがない rc.12 以前は、Python の主要3コマンドのヘルプ）。共通指示が使う Python の3ファイルは、あることだけを確かめる。更新後の失敗時には元の内容を戻し、旧版を確認して異常終了する。
- 配置先の実体の場所を確かめ、違えば拒否する。Claude デスクトップアプリのように、`%LOCALAPPDATA%` に作ったものを専用の写しへ移すアプリの中からは、他のプログラムに見えない版ができるため。その場合は通常のターミナル（アプリのターミナルパネルを含む）から実行する。
- 隔離試験用の `promote.exe preview-native DATA BASE SHA256` には、データと版の親ディレクトリの絶対パス、事前に確認した選択版の Binary を渡す。信頼するローカル配置で、版切替と同じ排他のもと、選択版の Go 実行物で `autopilot tick --dry-run` だけを呼び出す。Python は不要。中継を起動せず、Windows のタスク設定も変更しない。版や実行物の不一致、切替中、子の異常終了では予測を返さない。署名や検査の合間の一時的な変更までは判定できない。
- 版の排他記録は作成時のハンドルで保持し、処理が正常に戻った場合とエラーを返した場合に同じハンドルで削除する。強制終了やパニックで残った記録は自動削除しない。

マニフェストは UTF-8 の JSON。Data と Base は絶対パス、From と To は版名、Revision は承認済みタグの完全なコミット ID。Binary と PriorBinary は新旧 native/ai-org.exe の SHA-256 小文字。新規ビルドは native で go build -trimpath -buildvcs=false -o ai-org.exe ./cmd/ai-org を用いる。Tests、Claude、Gemini はその版の試験と独立レビューを確認した担当者が true にするローカルな申告で、署名検証や自動承認ではない。Preserve は版名の配列。

### 未完了の切り替えを確認する

1. 全体停止を維持し、予約・中継・編集と切り替え処理が終わったことを確認する。残った release.lock は保持者の終了を人が確認してから退避する。通常更新（routine）の途中で止まったときは routine.lock も残るので、同じように退避する（残すと、復旧の後も通常更新は busy のままになる）。release-pending.json や履歴は先に消さない。
2. 切り替え前の控え、元のマニフェスト、タグ、release-history.jsonl と release-previous.txt を照合し、履歴の最後の切り替え記録（begin・activated・restored・recovered・manual-intervention。prepared や activation-failed などは数えない）を見て、ai-org-home.txt が指す版を次の表に合わせる。違うときだけ人が直す（Base の下の版のフォルダーの絶対パスを1行、BOM なしの UTF-8 で書く。PowerShell 5.1 の `Set-Content -Encoding utf8` は BOM を付けるので使わない）。

   | 最後の切り替え記録 | 残り方 | ai-org-home.txt が指す版 | confirm-recovery が行うこと |
   |---|---|---|---|
   | begin・manual-intervention | 切り替えの途中 | 旧版（From） | recovered を追記し、pending を片付ける |
   | 同じ切り替えの activated | 切り替えは完了し、pending だけ残った | 新版（To）。旧版へ戻さない | pending だけを片付ける |
   | 別の切り替え、restored・recovered、または記録なし | begin の前に止まった、または復旧の後に pending だけ残った | 旧版（From） | pending だけを片付ける |

3. 開発リポジトリのルートで、元のマニフェストのまま promote.exe confirm-recovery manifest.json を実行する。排他下で版の参照、previous、From・To・Revision、残っている pending、新旧タグと各 HEAD、作業状態、両方の SHA-256 と起動を確認し、一致した場合だけ上の表のとおり片付ける。begin の直後に止まり release-previous.txt がまだ書かれていないときは、確認の後に From を書く（manual-intervention と activated では From であることが必要）。pending が既に消えていても、begin・manual-intervention なら確認できる。片付けに失敗したら同じコマンドで再試行できる。ai-org-home.txt も STOP も変更しない。拒否したときは、合わない項目を英語で1つ表示する。
4. 再開は別途確認する。正常な切り替え後に改めて切り戻す場合は新旧の版名・ハッシュを入れ替え、戻り先の Revision として旧版のコミットを指定して通常の手順を使う。

通常更新の元のマニフェストは、申請 current/ready.json の `Release` の中身。申請をそのまま渡すと invalid release request になるので、`Release` のオブジェクトだけを別のファイルに写して渡す。申請が残ったまま切り替えが完了していたとき（最後が activated）は、片付けの後に ready.json を `ready.json.<Revision>.applied` に名前を変える。変えないと、finish のたびに反映待ちと表示する。

「restored but audit failed」と表示したときも、表示ではなく履歴の最後の切り替え記録を見て表に従う（記録の取り消しにも失敗すると、旧版へ戻した後も最後が activated のまま残ることがある。このときは新版に合わせる）。

次のときは confirm-recovery では片付かない。

- release-pending.json が書きかけ・破損（broken or unreadable）：今の版は完全な内容だけを置くので、以前の版の中断かディスクの障害で起こる。手順1と2を確かめた後、このファイルに限り、消さずに Base の外へ移して保管する。最後の記録が begin・manual-intervention なら続けて confirm-recovery を実行する。それ以外は未完了ではないので実行は不要（nothing is unfinished と表示する）。
- release-history.jsonl が書きかけ・破損、または控えが壊れている：停止を維持し、信頼できる控えからの復元を個別に判断する。以前の版で人が直して次へ進み、begin や manual-intervention が閉じていない履歴も同じ扱い。
- 新版（To）の実行物や作業状態が確認に通らない：To のフォルダーを、同じタグのコミットと同じ SHA-256 の実行物に戻してから実行する。

履歴への追記は、1行を全部書いて同期できたときだけ残す。失敗したら書く前の長さに戻し、戻せないときや壊れた行の後には追記しない。

履歴がない環境は従来どおり。begin・manual-intervention が未解決の間、または履歴の破損・読取失敗時は予約、resume、prepare・apply・routine を拒否する。prepared や activation-failed などの準備・失敗記録では未解決状態は解除されない。

排他はこのツールと同じロックを使う処理、既存案件の編集ゲートが対象。外部からの直接書込み、同時の新規案件作成、既に起動しているサービスの切替、電源断からの自動復旧は保証しない。更新中の外部操作を避ける。共通設定や別配布のサービスは個別承認で管理する。

## 通常更新の申請と自動反映

Windows では %LOCALAPPDATA%/ai-org/current に固定の入口を置く。dev.py は extensions/dev/current.py の配置コピーで、同じ場所の location.json に data と project の絶対パスを設定する。Git の各フックはこの入口の --git-dir から使用版のフックを解決し、同名の処理に引数と標準入力を渡す。Claude Code の claude-guard と両担当の finish は同じ入口を使う。参照の確認は python dev.py --home で行う。

通常の改善は包括承認の対象で、タグごとに利用者の確認を求めない。担当AIが使用版から候補までの差分全体を確認し、下記の対象に限って、試験とレビュー後に current/ready.json を一時ファイルから置換して登録する。更新処理はこのファイルを自動生成しない。Release には前節のマニフェストをオブジェクトとして格納する。AuthorizedTag に担当AIが包括承認の対象と判定したタグ名（To と一致必須）、Tested・ClaudeReviewed・GeminiReviewed にそれぞれ確認した完全なコミット ID、OpenMajor に残件数、RoutineOnly に通常更新かどうかを指定する。これらはローカルな申告。範囲や検証結果が不明な場合は登録しない。

対象は README、STATUS、docs の Markdown、native/cmd 内の phase-report、runstats、watch-report、complexity、impact の Go ファイルに限定する。使用版から候補までの差分に対象外の変更が混じる場合は個別の反映手順に戻す。既存の main と HEAD、タグのコミットが一致することも必要。必要なローカルタグは担当AIが事前に作成する。GitHub への push はタグも含めて別途利用者の承認が必要。

ai-org 本体で --project を明示した通常の finish 成功後だけ routine が動く。対象版を隔離配置し `native/verify.ps1` を実行する（`.ai-org.json` の検証と同じもの）。ロック取得後に申請内容・差分と編集状況を再確認する。成功時は申請をコミット別の .applied に変更する。失敗時は履歴・現在版・申請を照合してから次の処理を判断する。編集権返却済みの finish をやり直さない。Git の操作や commit 単独では動かない。

隔離試験で指定キューの予測を調べるには、preview-native DATA BASE SHA256 の末尾に `--queue case-<小文字16進数32桁>` を付ける。指定した案件に一致する読取専用の応答だけを返す。通常予測と指定キューの予測は別々に検証し、いずれも実行を許可しない。

切り替え（apply と通常更新）には、全体停止の印 `autopilot/STOP` が必須。`ai-org.exe autopilot stop` で置き、予約（`autopilot/LOCK`・`LOCK-2`・`LOCK-3`）がなくなってから切り替え、確認の後に `resume` で戻す。利用者が置いた停止は戻さない。通常更新も、印がなければ反映を見送り、申請はそのまま残す。停止と予約は、全案件のロックを取った後と、`release-pending.json` を書いた後の2回確かめる。2回目で止まったときは、その記録を消し、使用版は変えない。

自動運転は、予約を作った後に `ai-org-home.txt` の指す版の親フォルダーを見て、`release.lock` か `release-pending.json` がある場合や、履歴の確認で未完了や異常が分かった場合は予約を返して始めない。使用版の記録がないデータでは調べない。Python の入口は、呼び出し元の tick が `release.lock` を持つため、`release-pending.json` と履歴を見る。固定の旧版（`tools/autopilot-53cc059`）は `release.lock` と `release-pending.json` を見るが、履歴の確認がない。使用版だけを替えても旧版が動くため、予約タスクと手動の `tick.cmd` の両方を更新し、照合が済むまで停止の印を維持する。

## 消灯例外の運用（2026-12-28 利用者指定）

利用者指定（2026-12-28）。本項は本書中の両モデル必須の例外。通常作業・使用版切替・正式完了の判定直前に、native/cmd/promote の review-display で確認する。off（本体とセッションの両方が消灯、ロック解除中）なら Gemini には依頼せず Claude の実レビューのみを必須とする。対象の版・時刻・消灯判定・Claude の結果・未解消の重大指摘ゼロを記録し、Gemini を合格扱いしない。on（減光を含む）は従来どおり両モデル必須。ロック・不明・不一致は省略不可、送信も保留。既出の重大指摘は解消と再確認を要する。送信済みの重複送信は禁止。試験・停止・保留・個別承認・独立レビューは維持する。

親案件 outputs/run/review-promote.exe review-display を使う。自動レビューは呼出前に確認し、off なら送信予定を作らず Claude の確認へ進む。gemini-app.ps1 の終了コード5も同じ扱い。既存の送信記録、下書き、未確認の回答は消さず再送しない。送信保留時は判定を更新する。ロック中は旧記述より本項を優先する。切替と正式完了はそれぞれ直前に再測定し各記録を60秒以内に作成。復元に失敗したら停止して記録し、後続に進まない。

開発リポジトリの native で go build -trimpath -o <作業先>/review-promote.exe ./cmd/promote 。review-display は通知の初期値を取得し、異常時は unknown となる。消灯例外の切替には今回の対応版を使う。従来の切替ツールに合格フラグを偽って渡さない。

- 消灯時の manifest は Tests と Claude が true、Gemini が false。OffReview に {"ClaudeRevision":"対象40桁コミット","OpenMajor":0} を明示する。routine の外側は GeminiReviewed を空にし他の検証を維持。準備・切替直前・切替後に実測し、途中の点灯等を検出した場合は中止または復元。両モデルを確認済みの場合は OffReview なしで従来の形式を使う。
- 履歴の集計は現在の画面状態とは独立。消灯例外では Work の Commit と OffReviewCommit に同じ完全な40桁を指定し、Gemini は false。Claude・試験以降の display-off 証跡（通常の証跡形式、Summary に実測・重大指摘なしと判断根拠）を残す。release と acceptance にそれぞれ DisplayOffAt を記録する。直前の証跡以降、各 Recorded まで60秒以内の時刻が必要。同一版の Gemini 証跡が既にある場合は例外扱いしない。ローカル記録は署名なしで、作成者の真正性は検証しない。
