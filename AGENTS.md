# ai-org の開発ルール（Claude Code／Codex 共通）

このリポジトリは AI自律基盤 ai-org のコード。基盤の改修も、基盤の案件として進める。

設計や開発方針を決めるときは、長期方針 `docs/VISION.md` を読む。技術・組織構造・学習方法・この `AGENTS.md` 自体も、AIの進化に応じて見直す。見直しが正式に反映されるまでは、現行の権限と停止手順を守る。

- 案件：「ai-org：AI自律基盤の git 管理と必須化」（case-548945667cd645a5a2c60cb03a5f7b56）。データフォルダー `Documents\ChatGPT\AI駆動×AI駆動\app-relay\cases\` にある。
- 編集の前に、使う版の作業コマンド `python ai_org.py start --case <案件ID> --agent "<担当とセッション名>" --token-file <パス>` を実行する（work-state 確認・claim・方針確認をまとめて行う）。コミット・push・ブランチ操作も編集に含める。作業を終えたら `finish` で編集権を返す。使い方は README の「作業コマンド」、基盤の手順の詳細は `docs/WORKSPACE_HUB.md` と案件フォルダーの AGENTS.md。
- 開発中のコード（このクローン）ではなく、使う版（`%LOCALAPPDATA%\ai-org\<版>`）の作業コマンドを使う。
- 担当予定は案件の ROLES.json（ユーザーが画面で設定）に従う。AI は ROLES.json と `.editing` を編集しない。
- データ（cases、inbox、data、knowledge-vault、work-test）をリポジトリに入れない。テストは一時フォルダーを使う。
- 通常の改善は利用者の包括承認済み。使用中の版から候補までの差分全体が [通常更新の対象](native/cmd/promote/README.md) に収まる場合、担当AIはタグごとの利用者確認なしでローカルタグの作成と使用版の切り替えを進めてよい。対象コミットの試験と両モデルのレビュー、重大指摘の解消・再確認を記録し、通常更新（`routine`）の検証と排他制御を通す。停止・保留は解除しない。
- 対象外の変更が混在する場合や範囲を判定できない場合の使用版切り替えは、利用者に個別確認する。データフォルダーの旧コードの置き換え、共通設定（Claude Code・Codex・git）の変更、GitHub への push（タグを含む）も引き続き項目ごとに確認する。
- 中核（hub/）に開発固有の処理を入れない。開発向けの機能は拡張として分ける。
- 画面（UI/UX）を作る・変える作業では、先に `docs/DESIGN.md` を読み、チェックリストで確かめ、終わりに同文書の「学習記録」へ学びを1件以上足す。
- Claude と Gemini の実モデルレビューを受け、重大指摘は解消して再確認を受ける。Codex のレビューはその代わりにならない。
- 確認コマンド：`cd hub && python -m unittest discover -p "test_*.py"`。
