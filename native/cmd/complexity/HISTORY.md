# 過去の構造指標の増加

以下は未承認の調査記録。理由は各部品の役割から推定したもので、増加の妥当性は個別に確認する。現在の台帳には流用しない。

## 旧基準 baseline.json から 62d4024be79a0b8e86405613449a937ef65caff0 まで

64件。Package は新しいパッケージを表す。

| 部品 | 増加した指標 | 変更の目的と確認事項 |
|---|---|---|
| cmd/ai-org | Files 9→25、Functions 29→176、Branches 286→945、Edges 88→247 | 案件操作や進行状況の入口を追加し、引数の検査と実処理の呼び分けを行う |
| cmd/check | Files 2→17、Functions 5→62、Branches 32→398、Max 15→31、Edges 15→108 | Pythonを使わず隔離した検証を起動し、各コマンドの失敗や終了値を確かめる |
| cmd/claude-lead | Package 0→1 | 実装担当に合わせて起動経路を分け、担当固有の引数を閉じ込める |
| cmd/codex-watch | Package 0→1 | 監視からの起動を切り出し、通常の対話とは別に終了状態を扱う |
| cmd/complexity | Files 1→2、Functions 7→13、Branches 37→100、Max 10→15、Edges 9→25 | ソースから依存と分岐を抽出し、指標の増加を比較して出力する |
| cmd/forward | Package 0→1 | 使用版への転送を共通化し、呼び出し側に版の選択を重複させない |
| cmd/impact | Files 1→6、Functions 2→31、Branches 21→181、Max 15→26、Edges 9→35 | 変更範囲を追跡し、再検証が必要な対象と確認事項を示す |
| cmd/launch-routes | Package 0→1 | 起動経路を列挙し、間接的な呼び出しの見落としを防ぐ |
| cmd/measure | Functions 4→6、Branches 19→23 | 測定の入力と集計処理を分け、期間ごとの比較を可能にする |
| cmd/phase-next | Package 0→1 | 後続案件の選択を独立させ、依存する処理の順序を確認する |
| cmd/phase-report | Package 0→1 | 進行状況を段階ごとに集計し、未完了の項目を区別する |
| cmd/promote | Package 0→1 | 版の切替と切替中の失敗からの復旧を一つの手順で扱う |
| cmd/runstats | Package 0→1 | 実行記録を集計し、実行ごとの所要時間を比較する |
| cmd/sync-plan | Package 0→1 | 同期の計画を実行と分け、反映の前に対象を確認する |
| cmd/watch-report | Package 0→1 | 監視の結果を別に集計し、実作業の記録と区別する |
| extensions/autopilot | Files 4→53、Functions 25→292、Branches 204→1851、Max 38→41、Edges 31→209、DuplicateBodies 0→1 | 自動起動の可否、利用枠と段階ごとの承認を検査し、停止中の実行を防ぐ。ダイジェスト検査の重複は不要で、81e4f92 で共通化済み |
| extensions/dev | Files 5→6、Functions 37→80、Branches 236→376、Edges 57→77 | 開発リポジトリの登録と編集権を照合し、別の案件への書き込みを防ぐ |
| extensions/dev/branchbind | Package 0→1 | ブランチと案件の対応を独立して確認し、操作対象の取り違えを防ぐ |
| extensions/mcp | Files 47→59、Functions 340→504、Branches 1308→1973、Max 14→24、Edges 336→463 | 外部からの依頼の権限と記録を照合し、監査と再実行の判定を分ける |
| extensions/relay | Files 5→10、Functions 31→84、Branches 231→447、Edges 46→81 | 担当間の受け渡しで応答形式と停止条件を確かめる |
| internal/allocate | Package 0→1 | 担当者の利用枠と更新時刻を検査し、古い記録を余裕と扱わない |
| internal/batch | Package 0→1 | 複数の案件に同じ操作を適用する際に対象と結果を個別に扱う |
| internal/casestore | Branches 274→276 | 案件の読み書きで不正な入力や保存時の異常を判別する |
| internal/casetemplate | Package 0→1 | 案件のひな形の処理を案件の保存処理と分ける |
| internal/catalog | Files 3→5、Functions 37→61、Branches 174→312、Edges 34→58 | 案件一覧の読み取りと警告を集約し、一部の欠損を区別する |
| internal/editing | Functions 78→82、Branches 343→357 | 保持者と停止状態の確認を分け、編集権の誤った取得や解放を防ぐ |
| internal/intake | Package 0→1 | 受信箱の下書きを確定前に検査し、登録済みの案件と区別する |
| internal/preview | Package 0→1 | 実行前の確認内容を生成し、実行そのものから分ける |
| internal/receipt | Package 0→1 | 操作の記録を独立させ、後から処理結果を照合できるようにする |

## 62d4024be79a0b8e86405613449a937ef65caff0 から 83ca7056e47d946015e11caed0ed4ab8731d691d まで

33件。Package は新しいパッケージを表す。

| 部品 | 増加した指標 | 変更の目的と確認事項 |
|---|---|---|
| cmd/ai-org | Files 25→27、Functions 176→195、Branches 945→993、Edges 247→264、Import ai-org/native/extensions/progress | 案件操作や進行状況の入口を追加し、引数の検査と実処理の呼び分けを行う |
| cmd/complexity | Files 2→3、Functions 13→16、Branches 100→119、Max 15→16、Edges 25→33、Import ai-org/native/cmd/complexity/funcsize、Import errors、Import io、Import time | ソースから依存と分岐を抽出し、指標の増加を比較して出力する |
| cmd/complexity/funcsize | Package 0→1 | 関数ごとの分岐、同名、例外と増加理由をパッケージ集計と別に検査する |
| cmd/promote | Functions 43→44、Branches 248→251、Max 26→27 | 版の切替と切替中の失敗からの復旧を一つの手順で扱う |
| extensions/autopilot | Files 53→54、Functions 292→295、Branches 1851→1858、Edges 209→212 | 自動起動の可否、利用枠と段階ごとの承認を検査し、停止中の実行を防ぐ |
| extensions/desktop | Files 9→10、Functions 72→76、Branches 165→177、Max 8→9、Edges 36→38 | 案件の詳細と全体の進み具合を区別して画面に表示する |
| extensions/dev | Functions 80→83、Branches 376→392、Edges 77→78 | 開発リポジトリの登録と編集権を照合し、別の案件への書き込みを防ぐ |
| extensions/progress | Package 0→1 | 順番表と実行記録をまとめ、記録が欠けた場合も保留を表示する |
| internal/allocate | Functions 17→21、Branches 146→162 | 担当者の利用枠と更新時刻を検査し、古い記録を余裕と扱わない |
