# ai-org 開発状況

更新: 2026-12-22（Claude Code ai-org efcf2735、中継 todo-5fec5f347627、P1-45 レビュー指摘の修正）

状態: P1-45（case-423146d4c02047b2bed8acd05206f08c）の本番用ファイル境界を Go の標準ライブラリで実装した（新モジュール native/go.mod、module ai-org/native、Go 1.25 以上。製品の既存コード・使う版・設定は変更なし、実データには未接続）。native/internal/casestore：Open(casesDir, caseID)・Close・Read・Create（既存は上書きせず fs.ErrExist）・Remove・WithLock に加え、work-control.json の更新用に Replace（原子的な置換）を追加。信頼済みの絶対パス casesDir 直下の case-＋小文字16進32桁だけを受け付け、案件フォルダーが再解析点でない実フォルダーで TASK.json の id が一致することを確かめる。扱うのは .editing の owner.json・work-control.json と gate だけ。境界は os.Root（案件フォルダー・.editing の作成）と Windows のハンドルで守る：再解析点を辿らずに開き、再解析点でない・ファイルはリンク数1・ハンドルの最終パスが期待どおりかを使う前に確かめる。開いている間は案件フォルダーと .editing を削除共有なしで保持して入れ替えを防ぐ。書き込みは一時ファイルに書いて fsync し、.editing のハンドルを基準にした名前の変更（NtSetInformationFile、Create は上書きなし）で公開。上限200,000バイト、失敗時は原本を保持し一時ファイルを残さない。削除は確かめたハンドルを削除指定する。gate は Python と同じ先頭1バイトの排他ロック（約124ms 待って ErrBusy）。一時的な共有競合（5・32・33）は短く有界に再試行。一時フォルダーの試験12件（引数・TASK.json の id・案件と .editing のジャンクション・名前の制限・上限と原本保持・ハードリンク・保持中の入れ替え拒否・保持中の置換失敗と原本保持・ロックの排他・Python の msvcrt.locking との相互排他・8並列の Create で1件だけ公開）が成功（5回反復も成功、go vet 成功、Linux 向けのビルドも成功）。ファイルのシンボリックリンクの試験は権限がなく省略された。説明は native/README.md。7f4bcc0 のレビュー（Codex。Gemini も下記の対応を条件に重大指摘なし）の4点を修正した：(1) TASK.json を hub の CaseStore.read に合わせて検査（BOM なしの UTF-8 の JSON オブジェクト、id の一致、schema_version は数値の 1 だけ、title・objective・acceptance・created_at が文字列、キーは大文字小文字まで一致し重複は拒否、ほかのキーは可）。(2) Replace でも置き換える既存の記録をリンク数1・再解析点でないことで確かめ、満たさなければ置き換えず元を保持。(3) .editing のハンドルを基準にした名前の変更の成功をコミット点とし、その後の最終パスの照合をやめた（公開済みなのに失敗を返して owner のトークンを失うことがない）。(4) 操作中（WithLock の fn の実行中を含む）の Close は ErrBusy を返して保持を外さない。WithLock の中でも Read などを使える。試験を14件に増やし（TASK.json の受理3形・拒否18形、ハードリンクの記録の Replace 拒否と原本保持、WithLock 中の Read・Replace と Close の ErrBusy・保持の継続・二重 Close・Close 後の拒否）、5回反復・go vet・gofmt・Linux 向けビルドも成功。ファイルのシンボリックリンクの試験は権限がなく引き続き省略。push・設定変更・課金なし。番を Codex に交代する。

次の作業: Codex の番。追加確認と P1-46 以降の本番用 Go の実装・統合は Codex。子案件の ToDo と Notion は親 Codex が記録。

## 直前の記録（Go 単独化）

更新: 2026-12-22（Codex ai-org Go単独化）

状態: P1-42・P1-43（33eb5e4、fcd32ed）。Claude CodeとGemini再レビュー済み。親案件outputs/p1-43-native-goにログ、tools/experiments/native_goに再現手順を保存。

P1-42　Claude CodeがGo試作の読み取りでWindowsエラー5、32、33だけ5ms・15ms後に再試行するよう修正。合成案件で3言語が同時に読み、書き手を交代して各60更新した比較で、Goの読み取りI/O失敗は142件から0件に減少。読取総数は負荷で変動。Go単独版では固定のgateを読み取り時に共有、更新時に排他で取得。取得前だけ最大19回、指定待ち合計124ms。長時間のロックはbusyを返し、原本は変更しない。

P1-43　Windows用Go単独試作をtools/experiments/native_goに追加。Go標準ライブラリだけで7操作と照合を実行。事前保存した4,437件の期待値に対し、直列と別プロセスの参照を重ねた並行試験でそれぞれ全件一致。外側での再実行なし。Pythonへの振り分け0件。ロック取得失敗0件。10プロセスの競合試験で同一要求の成功は各組1件。旧版からの独立照合でも全件一致。試作の適用範囲は合成データのみ。実運用でのPython版との同一案件への同時アクセスは未対応。

Go 1.27.5でビルドし、PATHをWindowsのSystem32だけにしたプロセスで確認。保存境界60件、特殊文字と文字数、長時間ロック、異常終了17地点の再起動・再実行と残存一時ファイルを検証。対象はWindows実ファイルの合成案件。電源断や全基盤の移行は範囲外。

次の作業: Pythonに戻さない完全移行を目標とする。Goをこの7操作の移行候補とし、本番用に案件フォルダー境界・実体照合、トークン受け渡し、担当交代とrecover、履歴・CLIの契約を移植する。旧版と同じ案件を同時更新せず、停止した複製で移行・切戻しを検証する。合成用の障害注入を本番に持ち込まない。既存の使用版rc.7、共通設定、リモートは変更なし。

## 前回までの記録

更新: 2026-12-22（Claude Code ai-org efcf2735、中継 todo-9bbabc5d67a9、P1-42 Go の読み取り競合のレビュー結果）

状態: P1-42 の Go 試作の読み取り競合に対策した（比較専用の試作。製品コード・使う版・設定は変更なし）。親案件 outputs/p1-43-win/trial.go を outputs/p1-42-go/trial.go にコピーし、read(name) で Windows の一時的な共有競合（エラー 5・32・33）だけを短く有界に再試行する（待ち 5ms・15ms の計2回、合計20ms。Python の読み手と同じ）。ファイルがないときはすぐ「なし」を返し、それ以外のエラーや再試行後も続く競合は従来どおり io として返す。読み取りだけを繰り返すので書き込みは再実行せず、記録を壊さない。rc.7 の環境で、既存の Go（go1.27.5、GOTOOLCHAIN=local・GOPROXY=off・一時 GOCACHE）で go vet と go build が成功した（実機試験は利用者が別途実施）。レビュー結果：33eb5e4 は Codex・Gemini とも比較試作として重大指摘なし。Codex が Windows の一時案件で、既存の3言語が同時に読み取る中で各言語が順に60回書き込む比較を行い、Go の読み取りの I/O 失敗が 142→0 件になった。push・設定変更・課金なし。番を Codex に交代する。

次の作業: Codex の番。P1-43 の Go 単独化を Codex が実装。子案件は Codex が管理（ToDo と Notion も親 Codex が記録）。

## 直前の記録（追加比較）

更新: 2026-12-22（Codex ai-org 追加比較）

状態: 使用版は v0.3.0-rc.7。開発版でP1-42（d8db797、daec64d）とP1-43の比較を継続し、Claude CodeとGeminiが再レビュー。重大指摘なし。試験結果は親案件のoutputs/p1-42-win/WRITER.md と outputs/p1-43-win/MIXED.md。比較試作は案件内に限定。

P1-42　Windowsの一時案件で3言語が連続読取中にPythonが60回更新。操作全体の再試行は各3周でrc.7が83回、Claude Codeの7回置換案が13回、最終案が0回。60操作の所要中央値は9.28秒、4.00秒、2.30秒。最終案は置換時のみ1〜15msと30ms待ち、指定待機の合計150ms、最大17回。実時間には処理時間なども加わる。開発版の再測定5周300更新でも外側の再試行0回。競合の恒久的な消滅は保証しない。長時間の共有違反時に原本を保持し解除後に再実行できた。Go試作の読取I/Oエラーは別途対策が必要。

P1-43　合成案件で実行前に入力と既存ファイルを検査し、深さ100以上・整数の負のゼロ・浮動小数・非有限数・サロゲート候補・JSON不正などは現行Pythonを使用。実行後の別言語での再試行はしない。Rust併用・Go併用とも4,437件一致（各3,264件がネイティブ処理、1,173件がPython処理）。指数表記30件・負のゼロ15件・通常整数15件の保存境界と80・100・129・220段の保存も確認。単独書き込みの比較実験に限定。全入力の振り分けにPythonを使用しており、単独移行や並行運用は未承認。

確認: hub 110件成功。従来3実装の異常終了51点・共有違反と8並列20組も再確認。通常のClaude CLIは認証期限切れの応答、夜間用の無人認証はrc.7の実読取まで成功。アプリ経由でレビュー完了。
次の作業: 夜間は対象の技術的保留を確認してP1-44の実走を記録。P1-42のGo試作の読み取り競合、P1-43の振り分け判定と実行を単一の排他区間で処理する方式を検証。使用版は別途切り替えるまでrc.7を維持。

## 前回までの記録

更新: 2026-12-22（Claude Code ai-org efcf2735、中継 todo-1fd33b56a32c、P1-42 レビュー結果の反映）

状態: P1-42 の書き込み側を開発版で対策した（使う版・タグ・設定は変更なし）。hub/workspace_hub.py の replace_json は、原子的な置換（os.replace）が PermissionError（読み手が開いている間の共有違反など）で失敗したとき、従来の3回・待ち50ms＋100ms（合計150ms）から、短い待ちから段階的に延ばす7回（待ち 5・10・15・25・40・55ms、合計150ms で上限は増やさない）に変えた。書き込み本体（一時ファイルの作成・fsync）や操作自体は再実行せず、書き終えた一時ファイルの置換だけをやり直す。上限まで失敗したら元の記録を残して PermissionError を返し、一時ファイルを残さない。それ以外のエラーは待たずに返す。読み手側の境界の再検証と実体の照合（b1a86cf）は変えていない。test_workspace_hub.py に試験を追加（書き込み1回、待ちの順序と合計、上限での失敗と原本保持、共有違反以外の即時失敗）。長い性能試験は利用者が別途実行。レビュー結果：d8db797 は Codex・Gemini とも重大指摘なし。Codex の実機比較（3言語の同時読取・Python の書き込み60操作×3周）で、rc.7 から開発版へ試験側の外側の再試行 83→13回、所要時間の中央値 9.28秒→4.00秒。Python の読取のパス誤拒否・I/O 失敗はなし。競合が残るため短縮の効果は参考値。子案件 P1-42（case-11b830dedcd54790ba30fa90d5e3f4e2）の STATUS に記録し、子案件は番を Codex に交代した。push・設定変更・課金なし。番を Codex に交代する。

次の作業: Codex の番。P1-43 を Codex が実装。d8db797 の使う版への反映は利用者の判断。子案件の ToDo と Notion は親 Codex が記録。

## 直前の記録（rc.7 配布）

更新: 2026-12-22（Codex ai-org rc7配布）

状態: 利用者の承認で v0.3.0-rc.7（be2749a）をGitHubへpushし、配置先で全試験成功後に切り替えた。6ファイルとgitフックの参照先を変更。控えは %LOCALAPPDATA%\ai-org\backups\before-rc7-20261222-103636。独立運用のMCP pc-releaseは変更なし。
P1-44は使用版でも無人Claude Code・Codexの応答と実読取が全件成功。登録済みタスクの手動起動は10:37、終了値0で時間外。深夜枠・保留の模擬試験3件成功。既存2件の保留でdoctor総合は未通過。対象案件だけ深夜の定期確認で復旧後の実走を確認する。
次の作業: Claude CodeがP1-42書き込み競合とP1-43互換性を継続。開発版で検証し、完了時にCodexとGeminiが再確認。

## 前回までの記録

更新: 2026-12-22（Codex ai-org P1-42-43）

状態: 開発版の実装と試験を完了。Claude CodeとGeminiの再レビューで重大指摘なし。P1-44はdfb91ae、P1-42はb1a86cf。比較専用の試作と生の測定結果は親案件のoutputs/p1-42-win、outputs/p1-43-winに保存。

P1-42　Windowsの置換と並行したパス解決で拡張パス接頭辞とNTFSの削除中パスを観測（計5件）。ownerとcontrolの読み取りは毎回、開く前後で境界を検証し、読取前にハンドルとパスの実体を照合。共有違反等を含め最大3回（待機5ms、15ms）。拒否後の消失はエラー。JSONの不正や上限超過は即時拒否。
合成案件で3言語の書き手を交代し、各回3言語が同時読取。3周でPythonの読取14,616回、誤拒否・I/Oエラー0件。更新540回は試験側の再試行138回を含め完了。Go試作の読取I/Oエラー422件。悪意ある親ディレクトリの差し替えへの完全な保証は対象外。

P1-43　GoとRustのWindows専用試作で整形後UTF-8実バイト数を保存前に検査。巨大整数、HTML、U+2028/2029、入れ子、日本語12,000字と12,001字、拒否時の原本保持・現行Python再読を検証。基本境界400件で可否一致。指数表記の追加30件中11件で可否の差あり。超過保存なし。
7操作4,437件でPython 4,437、Rust 4,303、Go 4,287件一致。NaNと単独サロゲート関連を除く4,131件は全一致。両試作とも従来成功の15件を拒否。異常終了51点・8並列20組を確認。現行Pythonを維持し、本番移行を見送る。

次の作業: 残作業は、P1-42の書き込み競合を抑える方式の追加比較、P1-43の数値表記と非標準JSONの互換方針決定。P1-44は使用版への反映と反映後のdoctor --liveが未実施。使用版の変更は個別承認後。深夜の定期確認は対象の技術的保留に限定し、日中は解除しない。


## 前回までの記録

更新: 2026-12-22（Claude Code ai-org efcf2735、中継 todo-a1dcaeec17b3、P1-44 レビュー結果の反映）

状態: P1-44（case-f15dd5c05f6449c1a062b0b85881c4b9）の再発防止を開発版に入れた（使う版・設定・アプリ本体・保留制御・権限は変更なし）。デスクトップの Codex アプリ（親）から中継を動かすと、親専用の目印 CODEX_WINDOWS_REGISTERED_CORE=1 が中継の起動する単体の codex CLI に渡り、応答は通るがコマンド実行だけ「registered Core launch requires an installed app」で失敗していた。extensions/relay/relay.py の CliAdapter.env() で、Codex の子にだけこの変数を渡さない（名前の大文字小文字を問わない。無人・通常とも。Claude の子と親の環境、sandbox の指定は不変）。回帰試験を test_relay.py に追加。autopilot の doctor --live に、読み取り専用の役割で一時フォルダーのランダムな値を読めるかの診断（各 AI 1回の追加呼び出し）を足し、試験を追加。README に説明。レビュー結果：dfb91ae は Codex・Gemini とも重大指摘なし。Codex の実測で、開発版の doctor --live は応答と実際の読み取りの4項目が成功（終了コード1は既存の保留によるものだけ）。子案件 P1-44 の STATUS に実装・試験結果・使う版への反映待ち・Notion（親 Codex が記録）を追記し、子案件は番を Codex に交代した。push・設定変更・課金なし。番を Codex に交代する。

次の作業: Codex の番。使う版への反映（新しいタグの作成と切り替え）は利用者の確認後で、反映後に使う版の doctor --live で読み取り診断を確かめる。子案件の ToDo と Notion は親 Codex が担当。続いて P1-42。

## 直前の記録（P1-41 夜間の独立確認）

更新: 2026-12-22（Claude Code relay 20261222-022309-1a25、P1-41 夜間の独立確認）

状態: P1-41 の夜間の独立確認を1回実施（調査と合成データの試験のみ。製品コード・設定・使用版・実データの変更なし）。保留の判断は妥当。追加の指摘：Go は保存前の大きさの見積もりが実際の出力より小さく、200,000 バイトを超える control.json を書いて案件の表示を止める（重大、最大 1,198,632 バイト）。Rust・Go は時刻・IDの代わりの短い値で大きさを判定し、現行が拒否する約30バイト以内の超過を受け付ける。Rust は u64 超の整数を浮動小数に書き換える。照合が値の比較だけで、コーパスがサイズ境界に入らないため見逃した。読み取りの境界は3実装で同じ。Go の試験入口は ASCII 以外の 12,000 文字の方針で panic。詳細と再現用スクリプトは親案件 outputs/p1-41-win/night-review.md、要約は docs/PHASE1.md。既存の P1-41 のバイナリ（SHA-256 を記録）を一時フォルダーで使用。Codex のレビュー待ち（中継 20261222-022309-1a25）。

次の作業: Codex のレビュー。続いて P1-42（case-11b830dedcd54790ba30fa90d5e3f4e2）。試作を採用する検討では、night-review.md の採用条件（実際のバイト列で大きさ判定、旧データの保持か明示的な拒否、保存後の大きさと現行での再読み込みの照合、境界の試料の追加）を満たす。

## 直前の記録（P1-41 夜間比較）

更新: 2026-12-22（Codex ai-org P1-41夜間比較）

状態: P1-41（case-971c3e7d1bac42a5b166e1653fdcbe9b）のWindows実ファイル7操作試験を実施。親案件outputs/p1-41-winとdocs/PHASE1.md参照。Python 4437、Rust 4303、Go 4287件一致。現行成功15件を両試作が拒否。異常終了51点、8並列取得20回、変更漏れ6件を検証。Claude CodeとGeminiの再確認済み。製品移行保留。夜間の独立確認を1回予定。

次の作業: P1-41の夜間確認。続いてP1-42（case-11b830dedcd54790ba30fa90d5e3f4e2）でWindows連続読取中のパス拒否と保存時I/Oエラーを合成データで再現・分析。保護を緩めず本番変更は別途判断する。


更新: 2026-12-21（Claude Code ai-org efcf2735、中継 close-7c81c7e6ee19、P1-31・34 第一実験の完了処理）

状態: P1-31・34 の第一実験（272f8a4、中継 p131-b077de377901）は、レビューを経て完了した（実験報告として承認。本番移行は保留）。Codex のレビューは APPROVED で、5f22f19・272f8a4 の差分と実測を確認し、Go の初稿と修正版が全4,437件の出力を各5回再現した。修正版の明示的な拒否150件のうち、現行の Python で成功する操作は15件。MCP 62件（専用環境）と hub 105件も成功した。Claude の実モデルの追加レビュー（check-83cf4d3e84ab）と、Gemini の実モデルによる設計の再レビューは、どちらも重大な指摘なし。Codex の別実験では、13言語で正規化した判定74例が一致した。生の JSON の view 261件では、Rust（serde_json）と Nim（BOM 対策後）がそれぞれ251件一致し、現行が受け付ける NaN と単独のサロゲートの10件を拒否した。新規書き込み向けの厳格な仕様案64件（手製）では、Go と Rust が全件、現行の Python が56件、Nim が40件一致した。空の gate ファイルで、Rust 1.100.1 のファイル全域ロックと Python の1バイトロックが互いに排他になり、Rust を強制終了した後の再取得も5回成功した。Codex の再現キット（合成データだけ）は、案件の outputs/p1-31-codex/phase1-comparison.zip に保存した（リポジトリには含めない）。製品変更、push、設定変更、課金はなし。番を Codex に交代する。

次の作業: Codex の番。P1-31〜40 は登録済み。次は Rust で、Windows の更新を伴う6操作と view を、実ファイルの入出力・異常系込みで現行と比較する（Go は比較対象。Nim の現在の読み込み方式は採用しない）。全項目（エラーの種類、保存内容、編集権の記録）で照合し、cargo・serde_json などの導入は利用者の承認を得てから行う。異なる入出力の境界での速度は比べない。

## 直前の記録（P1-31・34 第一実験）

更新: 2026-12-21（Claude Code ai-org efcf2735、中継 p131-b077de377901、P1-31・34 第一実験）

状態: P1-31・34 の第一実験（調査と実験だけで、製品コードは変更していない）。本物の hub/case_editing.py（5f22f19）の判定部（work_control、current、control_view と、acquire・request_pause・acknowledge_pause・resume・confirm_direction・release）を Go の標準ライブラリで試作した。既存の Python を一時フォルダーの試験案件で実際に動かして作った合成コーパス4,437件と照合した。初稿は83件が不一致で、原因は3種類だった：strip の空白の定義（U+001C〜U+001F）、Python の json が受け付ける NaN、単独のサロゲート。修正版は不一致0件（一致4,287件、NaN とサロゲートの明示的な拒否150件）。本物の Python の振る舞いとして、resumed_at: null を再開済みと扱う、ASCII 以外の proof で TypeError、壊れた JSON が英語の例外のまま伝わる、acquire と valid_agent_name の基準が違う、を確認した。5f22f19 のレビューで分かった点（131手順の時間はプロセスの外側で測ったもの、各回の時間と生ログを残す、mypy＋assert_never で A・E を検出）も追記した。詳細は docs/PHASE1.md の「P1-31・34 第一実験」、再現用の一式は案件の outputs/p1-31-compat/。製品変更、push、設定変更、新規の導入、課金はなし（Go は既存の一時フォルダーのものを GOTOOLCHAIN=local・GOPROXY=off で使った）。Codex のレビュー待ち（中継 p131-b077de377901）→ 上記のとおり承認済み。

次の作業: Codex のレビュー。採用する場合は、コーパスの形で本物の CLI への仕様テストを作る。NaN・単独のサロゲート・resumed_at: null・TypeError の扱いを仕様として決める（製品の変更になるので、利用者の判断が必要）。Codex の追加実験は別に担当している。

## 直前の記録（P1-29 追加検証）

更新: 2026-12-21（Claude Code relay 20261221-220448-932d、P1-29追加検証）

状態: P1-29の言語比較を追加検証（調査と実験のみ、製品コード変更なし）。本番の編集権・停止・再開・方針確認・復旧・担当交代を縮めた同一仕様をPython・Go・Rust・C# 5で試作し、追加仕様（案件の保留）と変更漏れ5種の検出を実測。4言語ともv1 104手順・v2 131手順の出力が一致。漏れはRustだけA・Eの2/5をコンパイル時に検出（Eは書き方による）、他は0/5。全言語で共通の黒箱テストが5/5を検出（B・Dは1手順・1ケースだけ）。変更量はPythonが最小、コードはGo・Rustが約1.7〜1.8倍。C#は初回にFile.Replaceの一時的失敗、Pythonはレビューでisdigitの不具合を発見し修正。推奨：全面移行はせず、中核はPythonのまま、本物のCLIに言語に依らない仕様テストを作る→承認後に型検査器を測る→Gitフックの内訳次第で判定部だけGoの単体CLIを試す。撤回条件つき。詳細はdocs/PHASE1.md「P1-29 追加検証」、再現用ソースと結果は案件outputs/p1-29-lang/。hub 105件成功。Claudeサブエージェントの読み取りレビュー（中11・軽微11）に対応し再測定、再レビュー・Gemini実モデル・Claudeアプリの実モデルレビューは未実施（親Codex側で確認が必要）。push・使用版切替・共通設定変更・新規インストールなし。Codex のレビュー待ち（中継 20261221-220448-932d）。

次の作業: Codexのレビュー。採用する場合は第1段（本物のCLIへの黒箱の仕様テスト、control_viewの既定値に落ちる分岐の見直し）。第2段の型検査器の導入は利用者の承認が必要。P1-10〜12は従来どおり。

## 直前の記録（Phase 1比較）

更新: 2026-12-21（Codex ai-org Phase1比較）

状態: Phase 1の言語比較・形式検証と検証基盤の変更を完了。P1-29/30追加で計30件。7言語の起動込み合成判定、TLA+、Dafny、Z3を比較。中核はPythonを維持、開発版の全件検証を既定3並列に変更。TLCは16状態、実装側は112通り。355件全合格、直列112.161秒、3並列66.145秒（MCP必須）。Claude Codeコードレビュー、Gemini設計レビュー再確認済み。詳細はdocs/PHASE1.md。親案件outputsのimprovements-30.md、phase1-languages.json、phase1-jobs1/3.jsonと各検証記録を参照。使用版・共通設定の変更、pushなし。

次の作業: Phase 1継続。P1-10の選択漏れ評価、11再利用条件、12重複整理を先行。実行省略は未導入。13〜15、22、25の残りとPhase 2以降は未完。実GitやUIの他言語移行は効果未測定。今回の言語順位は合成CLIに限定。

## 直前の記録（Phase 1初回）

更新: 2026-12-21（Codex ai-org 改善27施策）

状態: Phase 1 途中。元の27施策とP1-28先行リファクタリング・言語選定を正式登録（親案件 outputs/improvements-28.md）。tools/check.py の差分候補・全件照合・時間計測・未検証表示・MCP必須モードを追加。Devテストで環境全体の復元がWindowsの空のGit設定を消す問題を対象キー限定で修正。全349件成功（outputs/phase1-baseline.json）。Dev単独でも27件成功、コミット27回で46.27秒。docs/PHASE1.md 参照。Claude Code CLI 実モデルが追加差分含め承認。既存のレポートパス指定時のエラーが遅い点は軽微。Geminiは初回送信済み・回答未取得、追加差分も未確認。次はレビュー確認、選択漏れ評価、再利用条件の検証。省略・使用版変更なし。未完のため交代なし。

## 直前の記録

更新: 2026-12-21（Claude Code ai-org a9c6d62c）

状態: request_pc_task の通常チャット（claude_app・gemini_app・research）で、Claude・Geminiのアプリが停止中またはトレイだけのとき、送信前に限り自動起動する機能を追加（共有の uia_relay を含む）。テスト 中継111・MCP 62・hub 104 件成功。実機では、Claude（停止・トレイ）とGemini（トレイ・前の会話表示・サイドバー閉）から、自動起動→回答取得に成功（1依頼で起動1回）。Claude・Geminiの実モデルが再確認で重大・中なし。ローカルMCPの pc-release をバックアップ後に更新し、MCPを正常終了→登録済みタスクで再起動。health・Tunnel ready と、配置コードでの実機回答を確認。使用版rc.6・設定は変更なし。ChatGPT からの遠隔呼び出しは今回未実施。操作条件と制限は docs/MOBILE_PC.md を参照。

前回: 個人用の非公開Tunnel・単一クライアントとPC追加承認で request_pc_task を導入（Codex ai-org mobile、2026-12-20）。使用版rc.6は維持し、MCPだけローカルのpc-releaseへ更新。Claude・Gemini通常チャット、コード案2種、Edge、Excel、PowerPoint、ChatGPT通常チャットからの依頼を実機で確認。iPhone・Androidでの実機呼び出しは未確認。

担当: Claude Code ai-org a9c6d62c（担当予定どおりの実装担当。レビュー担当 Codex）

## Claude・Geminiアプリの自動起動（2026-12-21）

- 利用者の依頼：「ClaudeとGeminiのアプリが停止している場合は自動で起動して実行するようにしてください。実装から動作確認、こちらの環境の更新、commit pushまで」。
- 仕組み：`AppAdapter(launch=True)` は `pc_tasks.ask_app` だけが使い、send 要求にだけ launch を付ける。uia_relay.ps1 は、send・chat・claude/gemini・pending_only でないときに限り、プロセスまたは窓がなければ固定の起動先（Claude：explorer.exe＋固定のストアアプリID、Gemini：`%LOCALAPPDATA%\Google\Gemini\Gemini.exe`）を起動する。起動前に WinVerifyTrust で署名を検証し、署名者の組織名（Microsoft Corporation／Google LLC）を照合する。本人の操作中・画面ロック中は起動しない。起動した回は必ず送らずに BUSY（launched）を返し、中継は以後 launch_wait（起動せず待つだけ）に切り替える＝1依頼で起動は最大1回。待機は sleep 合計と実経過の両方で上限（ask_app は180秒）。sleep の後、送り直す前に停止要求を再確認する。
- Codex レビュー（起動の繰り返し、pending_only、停止要求の再確認）に対応。
- 実機で見つけて直したもの：Gemini は起動直後にサイドバーが閉じ、新規チャットのボタンがない。新規画面が1つならそれを使い、そうでなく、サイドバーが閉じているときだけメインメニューを1回押す。また、PowerShell で `return , $f` の関数をパイプに直接つなぐと絞り込めない不具合があった（既存の `$before` も常に空だった）ので直した。窓が出た直後の画面の初期化を5秒待つ。
- 実機の終了操作：窓を閉じると、両アプリともトレイに残る（Geminiは初回だけ完全に終了）。Claude はトレイのメニューの「終了」で完全に終了し、Claude Code CLI は残った。Gemini のトレイには終了メニューがない（右クリックで窓が開く）。強制終了は使っていない。
- レビュー：Gemini アプリ（初回 CHANGES_REQUESTED→対応→再確認で残り1件＝署名未確認→署名検証を実装→APPROVED）。Claude は保存済み契約の CLI（道具なし、ClaudeText）で APPROVED、最新差分の再確認も APPROVED。Claude アプリの入力欄は行頭の字下げを作り替えるため、字下げの多い差分は書き込みの確認が合わず、送らずに止まった（安全側。docs に制限として記載）。未送信の自分の下書きは消した。
- 環境：`%LOCALAPPDATA%\ai-org\backups\pc-release-before-autolaunch-20261221-131707` にバックアップした後、pc-release の6ファイルを更新。MCP はコンソールへの Ctrl+C で正常終了し、タスク「ai-org personal MCP」で再起動（startup ready、health ok）。
- 未実施：ChatGPT（スマホ・Windows）からの遠隔呼び出しでの自動起動、PC 再起動後の確認。

同期: 2026-12-20 に利用者の承認を受け、未送信の7件（43e498f..26e01e5）とタグ v0.3.0-rc.5、v0.3.0-rc.6 を origin に push し、リモートの参照と照合済み。以下の push 待ちは各記録当時の状態。

## 自動運転 第1段階（2026-12-16）

- 2026-12-17：Claude の長期トークン（`claude setup-token`、約1年）の保存と受け渡しを追加（`autopilot.py claude-token set|status|clear`、利用者の依頼「作って」）。保存先は `~\.ai-org\secrets`（`icacls /reset` の後に本人と SYSTEM だけ）。自動運転が中継を動かすときだけ `CLAUDE_CODE_OAUTH_TOKEN` で渡し、relay は Codex 側から外す。doctor は保存日と残り日数を見る（未保存は失敗にしない）。Claude レビュー（重大・中なし、軽微7件は対応）・Gemini レビュー（重大2・中3 → ACL の /reset と saved の型を直し、残りは説明。再確認で重大・中なし）。テスト autopilot 41・relay 105。タグ v0.3.0-rc.6（1eef13f）を `%LOCALAPPDATA%\ai-org\v0.3.0-rc.6` に配置し、端末で全件成功（`outputs/rc6-switch.ps1 -DeployOnly`）。その後、使う版を rc.6 に切り替えた（利用者の承認「切り替えて」、docs/MIGRATION.md）。push は利用者の確認待ち。
- 2026-12-17：v0.3.0-rc.5（26d9058）を配置し、使う版（6か所）と MCP サーバーを rc.5 に切り替えた（利用者の承認「切り替えて」、docs/MIGRATION.md）。端末での検証は全件成功。push・タスクの登録・夜間の実走はまだ。利用者から「Claude の CLI のログインし直しも自動化できるか」→ `claude setup-token`（長期トークン、初回だけ利用者がブラウザーで同意）を自動運転が夜の実行のときだけ渡す仕組みを次の版の候補として提案。
- 自動運転の案件（case-a76b96ae4a6846919492dc864158a171）の設計第3版に沿って実装。利用者の判断：利便性を優先し、普段の Codex・Claude の設定と対話で使う relay は変えない。制限は無人モードだけ。見守り／無人は予定の項目ごとに選ぶ。専用 Windows ユーザーは今後の選択肢。
- relay：`--unattended`（cli だけ）。Claude は `--strict-mcp-config`＋空の MCP 設定、WebFetch・WebSearch を外す。Codex は `--ignore-user-config`・`--ignore-rules`（モデル・推論の強さ・Windows の sandbox だけ引き継ぐ）、network_access=false、承認なし。環境から `*_TOKEN`・`*_KEY`・`*_SECRET` などを外し（AI_ORG_* と CLAUDE_CODE_OAUTH_TOKEN は残す）、git の資格情報ヘルパー・SSH・端末入力を止める。`--result-file` で終わり方を JSON に書く。時間の上限と人の停止は例外の型（TimeLimit・UserStop）で分類。
- extensions/autopilot（新規）：tick（時間帯・全体ロック・1日の上限・予定から1件を選んで relay を最後まで実行）、done・time_limit 以外は案件を保留（release-hold まで再開しない）、自分の実行の RUNNING と編集権だけを recover で片付け、落ちた tick の残りも次の tick で片付けて保留、全体の stop／resume、schedule・limits、doctor（`--live` でログイン確認）、task-command（`--install` は使う版からだけ）。tools/check.py に追加。
- 検証：hub 104・dev 27・relay 104・autopilot 35・MCP 50 件すべて成功。実機：Codex は無人モードの指定で応答（git リポジトリ内）。Claude の CLI はログインの期限切れ（`claude.exe auth login --claudeai` が必要）。doctor で電源接続時のふたの動作「何もしない」を確認。tick --dry-run は時間帯の外で何もしない。
- レビュー：Claude サブエージェント（実コード照合）中6・軽微10 → 対応、再確認で新規の中1（task-command の tick.cmd 上書き）→ 対応、「重大・中なし」。Gemini（アプリ、未ログイン、要部を抜粋）中2・軽微2（中1はコード上当たらないと説明、中2のパイプ待ちは対応）→ 新しいチャットで再確認「重大・中なし」。Codex のレビューは未実施。
- 未実施：使う版への配置（新しい版）、タスクスケジューラーの登録、試験案件での夜間の実走（いずれも利用者の確認後）。承認待ち（段階 C）・報告・MCP からの操作は第2段階。
- 気づいたこと（別件）：Codex の利用者の実行規則ファイルに GitHub のトークンが平文で入っている（値は表示していない）。利用者に失効と作り直しを勧める。

## 受信箱の下書きの確定を AI から（2026-12-16）

- 利用者の方針：ai-org は主に Claude・ChatGPT から操作し、画面は主に一時停止に使う。確定ボタンに頼らず AI から確定できるようにする。MCP 経由の下書きを AI が確定できることも仕様として了承済み。
- `workspace_hub.py confirm-draft --draft <ID> --agent <担当名> [--plan] [--no-alternate]`（3f5f7b5 で追加）から、ローカルで置いた下書きだけに限る印の確認を外した。画面と同じ CaseStore.create を通し、下書きの内容は変えず、確定した担当名を TASK.json の confirmed_by に残す。--agent は制御文字を拒否。
- MCP に `confirm_case(project_id, draft_id)` を追加（スコープ cases:write、既存の接続のまま使える）。自分のプロジェクトで登録した下書きだけを案件にし、そのプロジェクトに共有する。別プロジェクト・スコープなし・不正 ID は拒否。2回目は同じ結果を返す。作業は始めない。同意画面の表示を「案件の下書き登録と確定」に変更。
- 検証：hub 104・dev 27・relay 98・MCP 50 件すべて成功（MCP は専用環境 mcp-venv で実行）。
- 気づいたこと：このアプリの会話の一時フォルダー（`%TEMP%\claude\s\<短いID>\scratchpad`）が、編集前フック（dev.py claude_token_file）の探す `%TEMP%\claude\*\<会話ID>\scratchpad` と食い違う。今回は会話ID名のフォルダーにトークンを置いて対応。フック側は未対応。
- 切り替え：v0.3.0-rc.4（33613a4）を配置し、使う版（6か所）と MCP サーバーを rc.4 に切り替えた（docs/MIGRATION.md）。共通指示の確定の手順も「AI が confirm-draft で確定」に変更。「AI社長の自動運転」の下書きを confirm-draft で確定し case-a76b96ae4a6846919492dc864158a171 になった。main（1b3ac77）とタグ v0.3.0-rc.4 を GitHub に push 済み（利用者の承認「push して」）。
- Gemini 実モデルレビュー（Gemini アプリ、未ログイン、差分の要点を提示）：重大2・中3・軽微1。同時確定で失敗する点（別経路が先に確定したら確定済みとして結び付ける）、draft_id の型検査、confirmed_by.via で CLI と MCP を区別、エラー文の文言を修正。所有権の指摘は requests テーブルで登録元プロジェクトを先に確かめているため当たらないと説明。再確認で「重大・中なし」。テスト2件を追加（MCP 50件）。
- レビュー：Claude サブエージェントの読み取りレビュー（前段の指摘のうち中1件は利用者の方針で仕様とし、低3件は対応済み）。Codex のレビューは未実施。

## MCP拡張（2026-12-16）

- 非公開接続の準備と残作業はdocs/PRIVATE_MCP_TUNNEL.md。公開HTTPSを前提とする案内を訂正し、今回の接続には公開トンネル・ポート開放を使わない。

- hubは変更せずextensions/mcpへ分離。専用SDK環境、依存固定、Windows ACL、ローカル接続承認、機微本文を含めないハッシュ監査と5000行自動退避を追加。
- ローカル停止の遠隔解除を拒否し旧方針を保持。依頼client/停止世代を開始前に再検査、失効で待機取消と実行中協調停止。再起動後の自動再送やrecoverはしない。
- Claude Web/ProとGeminiが実ソースを独立レビュー。指摘に対応し再確認。詳細と制限はdocs/MCP_VERIFICATION.md。
- 調査は遠隔の依頼・稿・レビューだけを送信。Gemini APIは明示opt-inの実装のみ、今回API要求0。通常Claude CLIは未ログインでAPIへfallbackしない。
- 公開トンネル試験は外部到達未確認で停止。MCPはloopbackで配置し、従来の通常利用はv0.2.5を維持。配布操作の結果は案件STATUSとoutputsを正本に記録する。

- researchを追加。Gitなしの案件でもChatGPT初稿→Claudeレビュー→必要時の修正→承認した稿だけoutputsへ新規保存。編集権・停止・実行ロック・識別子と本文の厳密照合を使用し、開発担当の交代はしない。
- 通常はapp。--mode apiと両側provider/modelを明示した場合だけ登録済み環境キーを使う。Gemini/Anthropic対応、自動API切替・自動再送なし。キー値やユーザー設定を保存・変更しない。
- 前段のAPI実装は両アプリ実レビュー済み。実API成功の過去記録は検証記録を参照。今回のネイティブ試験・レビューではAPI要求0。
- 実機で見つかった本文境界・Claude空行読戻し・ChatGPT過去位置の仮想化を修正。PowerShell偽オブジェクト回帰4件を追加。researchでは出典URLを表示名でなく文字列で出すよう双方へ依頼。
- 全225件成功（hub100/dev27/relay98）。PS構文解析・git diff --checkも成功。検証用子環境のみCodex注入ネットワークGit設定を除外、共通設定・フックは変更なし。
- 正常系は製品research --mode appで初稿→Claude APPROVED→834文字の承認稿保存、全文一致とURL文字列を確認。下書き非上書き・非送信、生成中の正式stop後の追加送信0/最終稿なし、試験案件のfinishも成功。
- Claude Codeアプリが実ファイルをRead/Grep、Geminiアプリが提示追加コードを独立レビュー。最新差分の確認対象は両者とも重大・中なし。CLI/APIレビューは使っていない。
- 電源接続中は画面電源オフ・スリープ・休止が「なし」。変更したのは画面電源オフ300秒→なし。バッテリー・サインイン設定は変更なし。

制約: 現行の日本語UI名と構造に依存する。今回の開始行が出た後で未完了→完了を観測できない短い返答、未知UI、先頭欠落は期限で停止。出典の実閲覧や正確さを中継自体は保証しない。実機の正常系は短い比較メモ・追加外部閲覧なしで、任意の長文・表・検索表示を一般保証しない。Claude入力欄では連続空行数を同一視する。

証跡: 案件outputsのv025-native-smoke-evidence.json、v025-native-latest-position.json、v025-native-app-reviews.md、v025-native-final-check.txt、native-approved-wordpress-20261210.md。経緯と以前のAPI/アプリ確認はdocs/RESEARCH_VERIFICATION.md。

配布手順: 正式タグv0.2.5を独立cloneし、配置先でも全テストを通してから、データ参照・Gitフック・Claude/Codex共通指示を同時に切り替える。通常app、APIは明示選択だけを維持する。旧版は戻すために残す。手順はdocs/MIGRATION.md。
