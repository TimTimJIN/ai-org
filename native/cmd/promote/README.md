# Windows で検証済みのタグを反映する

P1-93〜100。自動推進の起動や設定の変更は行わない。開発リポジトリのルートで、信頼するローカルのマニフェストを指定して実行する。Git と Go が必要。rc.12 以前へ戻すときだけ Python も使う。事前に切替承認を取得し、タスクの状態と実行中プロセスを確認する。全利用者の作業を止め、編集権を返してから apply する。

- plan は現在版、候補、コミット差、変更規模と保護版・整理候補を JSON 表示する。Preserve には共通フックなどが直接参照する版も指定する。.keep のある版は保護する。削除しない。
- prepare は承認されたタグを独立 clone し、Go で再ビルドしたファイルの一致を確認して配置する。既存の同名フォルダーは上書きしない。失敗した一時配置は調査のため残す。
- apply は prepare を含む。編集権と稼働ロックを確認し、ai-org-home.txt を置換する。前後でタグと HEAD、Git 状態、バイナリの SHA-256、ai-org.exe の3つのヘルプを確認する（Go のヘルプがない rc.12 以前は、Python の主要3コマンドのヘルプ）。共通指示が使う Python の3ファイルは、あることだけを確かめる。更新後の失敗時には元の内容を戻し、旧版を確認して異常終了する。
- 配置先の実体の場所を確かめ、違えば拒否する。Claude デスクトップアプリのように、`%LOCALAPPDATA%` に作ったものを専用の写しへ移すアプリの中からは、他のプログラムに見えない版ができるため。その場合は通常のターミナル（アプリのターミナルパネルを含む）から実行する。
- 隔離試験用の `promote.exe preview-native DATA BASE SHA256` には、データと版の親ディレクトリの絶対パス、事前に確認した選択版の Binary を渡す。信頼するローカル配置で、版切替と同じ排他のもと、選択版の Go 実行物で `autopilot tick --dry-run` だけを呼び出す。Python は不要。中継を起動せず、Windows のタスク設定も変更しない。版や実行物の不一致、切替中、子の異常終了では予測を返さない。署名や検査の合間の一時的な変更までは判定できない。
- 版の排他記録は作成時のハンドルで保持し、処理が正常に戻った場合とエラーを返した場合に同じハンドルで削除する。強制終了やパニックで残った記録は自動削除しない。

マニフェストは UTF-8 の JSON。Data と Base は絶対パス、From と To は版名、Revision は承認済みタグの完全なコミット ID。Binary と PriorBinary は新旧 native/ai-org.exe の SHA-256 小文字。新規ビルドは native で go build -trimpath -buildvcs=false -o ai-org.exe ./cmd/ai-org を用いる。Tests、Claude、Gemini はその版の試験と独立レビューを確認した担当者が true にするローカルな申告で、署名検証や自動承認ではない。Preserve は版名の配列。

release-history.jsonl で経緯を確認する。release.lock または release-pending.json が残る場合は再試行せず、保持者、現在の参照、release-previous.txt、切替前の控え、履歴を照合する。人の確認後に旧版を復元し、状態確認を終えてから残存ロックを扱う。手動の切り戻しでは新旧の版名・ハッシュを入れ替え、戻り先の Revision として旧版のコミットを指定する。

排他はこのツールと同じロックを使う処理、既存案件の編集ゲートが対象。外部からの直接書込み、同時の新規案件作成、既に起動しているサービスの切替、電源断からの自動復旧は保証しない。更新中の外部操作を避ける。共通設定や別配布のサービスは個別承認で管理する。

## 通常更新の申請と自動反映

Windows では %LOCALAPPDATA%/ai-org/current に固定の入口を置く。dev.py は extensions/dev/current.py の配置コピーで、同じ場所の location.json に data と project の絶対パスを設定する。Git の各フックはこの入口の --git-dir から使用版のフックを解決し、同名の処理に引数と標準入力を渡す。Claude Code の claude-guard と両担当の finish は同じ入口を使う。参照の確認は python dev.py --home で行う。

通常の改善は包括承認の対象で、タグごとに利用者の確認を求めない。担当AIが使用版から候補までの差分全体を確認し、下記の対象に限って、試験とレビュー後に current/ready.json を一時ファイルから置換して登録する。更新処理はこのファイルを自動生成しない。Release には前節のマニフェストをオブジェクトとして格納する。AuthorizedTag に担当AIが包括承認の対象と判定したタグ名（To と一致必須）、Tested・ClaudeReviewed・GeminiReviewed にそれぞれ確認した完全なコミット ID、OpenMajor に残件数、RoutineOnly に通常更新かどうかを指定する。これらはローカルな申告。範囲や検証結果が不明な場合は登録しない。

対象は README、STATUS、docs の Markdown、native/cmd 内の phase-report、runstats、watch-report、complexity、impact の Go ファイルに限定する。使用版から候補までの差分に対象外の変更が混じる場合は個別の反映手順に戻す。既存の main と HEAD、タグのコミットが一致することも必要。必要なローカルタグは担当AIが事前に作成する。GitHub への push はタグも含めて別途利用者の承認が必要。

ai-org 本体で --project を明示した通常の finish 成功後だけ routine が動く。対象版を隔離配置し `native/verify.ps1` を実行する（`.ai-org.json` の検証と同じもの）。ロック取得後に申請内容・差分と編集状況を再確認する。成功時は申請をコミット別の .applied に変更する。失敗時は履歴・現在版・申請を照合してから次の処理を判断する。編集権返却済みの finish をやり直さない。Git の操作や commit 単独では動かない。

隔離試験で指定キューの予測を調べるには、preview-native DATA BASE SHA256 の末尾に `--queue case-<小文字16進数32桁>` を付ける。指定した案件に一致する読取専用の応答だけを返す。通常予測と指定キューの予測は別々に検証し、いずれも実行を許可しない。

切り替え（apply と通常更新）には、全体停止の印 `autopilot/STOP` が必須。`ai-org.exe autopilot stop` で置き、予約（`autopilot/LOCK`・`LOCK-2`・`LOCK-3`）がなくなってから切り替え、確認の後に `resume` で戻す。利用者が置いた停止は戻さない。通常更新も、印がなければ反映を見送り、申請はそのまま残す。停止と予約は、全案件のロックを取った後と、`release-pending.json` を書いた後の2回確かめる。2回目で止まったときは、その記録を消し、使用版は変えない。

自動運転は、予約を作った後に `ai-org-home.txt` の指す版の親フォルダーを見て、`release.lock` か `release-pending.json` があれば予約を返して始めない。使用版の記録がないデータでは調べない。Python の入口は、呼び出し元の tick が `release.lock` を持つため、`release-pending.json` だけを見る。固定した場所の古い実行物（`tools/`）にはこの確認がないため、停止の印で止める。
