# ai-org 開発状況

更新: 2026-12-16

状態: 本人限定Secure MCP TunnelをRead/Use専用キーで起動。APIで本人組織・個人workspaceのみの関連付けを照合、doctorとruntime ready成功。OAuth metadata末尾/の307がHarpoon exact-targetで拒否される問題に、同一SDK handlerへの別名routeで対応。実HTTP試験とClaude/Gemini差分レビュー成功。修正版v0.3.0-rc.2をcommit/push・独立配置し全272件成功。ChatGPT画面のOAuth検出も成功し、token URLはTunnel shim、resourceはローカル設定と完全一致。本人用アプリの作成・専用redirect登録・OAuth承認は直前確認の返答待ちで、tool callはまだ未完了。終了チェックで同時認可コード交換の拒否が500となる競合を検出し、frozen SDK例外の伝播を保つトランザクションへ修正。v0.3.0-rc.3（0867bf2）をpush・独立配置し、配置先でもMCP全48件成功。サーバーをrc.3へ切替。Claude/Gemini追加レビュー高/中0。一般公開なし。

担当: Codex ai-org mcp-chatgpt（利用者の明示指示。ROLES.json未変更）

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
