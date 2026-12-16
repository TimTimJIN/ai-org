# MCP検証記録

更新: 2026-12-16（Codex）

v0.2.5を基盤に追加したWindows向けMCP拡張。公開運用前の検証版として配布する。
ROLES.jsonと中核hubの実装は変更していない。ユーザー指示に従いCodexが実装。

## 確認範囲

- 専用CPython 3.15、公式MCP SDK 1.30.0、全依存をrequirements-lock.txtに固定。pip check成功。
- 追加46件。実ソケットのHTTP、OAuth認可コード/PKCE、期限・失効・scope、公式ClientSessionのinitialize/list/tools呼出を確認。
- プロジェクトをまたぐ案件・ジョブ・成果物を拒否。下書きの冪等登録とdigest付き確定、公開ファイルのパス・サイズ・hashを確認。
- 偽モデルでResearchRelayの承認稿保存、編集権返却、待機中停止、再起動時非再送、ローカル停止の遠隔解除拒否、旧方針保持、古い待機依頼の取消とクライアント失効を確認。
- 実子プロセスでstdin/stdout、timeout、停止、大出力拒否、API/endpoint環境除去を確認。モデルAPIは呼んでいない。
- 私有の案件目的をMCP調査のプロンプトに含めないことを確認。
- 監査の連鎖、追記専用トリガー、退避と退避後の検証を確認。
- 既存225件と追加46件、計271件。Codex注入のGitネットワーク設定だけ検証の子環境から除き、共通設定やフックは回避していない。
- 遅延本文の実ソケット試験で同一laneの5本目429、POST/connectの本文待ちなし405、GET/healthの本文待ちなし200を確認。
- 未認証・エラー応答をConnection: closeとし、同時接続上限32の実サーバーで未完了本文120接続を12秒保持する間、通常health20回すべて200を確認。追加46件成功。

## 実モデルレビュー

- [Claude Web](https://claude.ai/chat/8c333d07-e149-47d9-a40e-322f8e907c68)：初回と修正版。承認照合・監査容量・cleanup・空scope等の指摘を修正。
- [Claude Pro / Opus 5.5](https://claude.ai/chat/8febb419-5931-4226-88d1-ece373e9f84d)：ローカル停止解除、古い待機ジョブ、finish競合、未認証レート制御を指摘。r4で修正し再確認を依頼。
- Claudeの最終判定：Connection: closeと接続保持試験を確認後、確認範囲で高・中0件、RC配置可。最後の差分は読み取り論理と当方の試験報告での判定。ChatGPT本体/CLI/モデルliveの未確認は残る。
- [Gemini](https://gemini.google.com/u/1/app/d004b014b54a25ad)：初回からr4までソースを提示。最終補足後は高・中の実害なし、意図した制約を区別しRC配置可との判定。最後の遅延本文対策は仕様とテスト報告ベースの確認。
- ソースの読取りレビューであり、モデルが当PCでテストを実行したという意味ではない。

## 未確認と配布上の制約

- ChatGPT本体のカスタム接続登録、Projectごとの接続選択、ChatGPTからのtool callは未確認。SDKクライアント試験と区別する。
- Claude CLIは未ログイン。アプリのProログインとは別。モデルを使ったMCP researchは未確認で、APIへ自動切替しない。
- Geminiは明示設定するAPIプロファイルの実装のみ。今回追加課金を許可・実行せず、APIプロファイルは無効。Gemini Webを操作するサーバーではない。
- Cloudflare Quick Tunnelの2つの試験ホストがDNS NXDOMAIN。代替SSHトンネルも外部到達を確認できず試験プロセスを停止。固定HTTPSホスト/Tunnelの準備が残る。
- MCP設定と専用環境はローカルへ配置。外部接続できる完成済みサービスとは扱わずloopbackで起動する。
- ChatGPT Projectの名前や引数を認証に使わず、静的OAuth clientにai-org projectを固定。ChatGPT内Project IDの証明は行わない。

運用と再現コマンドは[MCPガイド](MCP.md)を参照。常用公開はHTTPS到達と実モデル試験を終えてから行う。

## Secure MCP Tunnel互換修正（2026-12-16）

OAuthメタデータの末尾/付きURLを同じSDK handlerで直接処理する別名routeを追加。トンネルのexact-target制限は緩めず、既存Security境界・OAuth/PKCE/ACLを維持。follow_redirects=Falseの実HTTPで200/JSON一致/Locationなし/no-store/偽Host403を確認。test_mcp.pyは42件成功（別ファイル5件は総合検証で実施）。

Claude Pro Opus 5.5（https://claude.ai/chat/8febb419-5931-4226-88d1-ece373e9f84d）とGemini（https://gemini.google.com/u/1/app/d004b014b54a25ad）が提示実差分を読み取りレビューし、高・中0。Tunnel/SDKの動作は説明に基づく範囲で、製品実呼出の代替ではない。Claudeの運用確認事項は、登録転送先が127.0.0.1:8766だけであること、resource/redirect一致、更新・失効を実接続で確認すること。

### 同時認可コード交換の拒否応答（2026-12-16）

終了時の総合試験で[200,400]期待が[200,500]となる競合を検出。SDKのfrozen TokenErrorをgenerator context managerが再送出する際の__traceback__代入がFrozenInstanceErrorを起こしていた。State.connectをクラス式Transactionへ置換し、BEGIN IMMEDIATE、commit/rollback/close、元の例外の伝播を維持。二重発行の防止は既存のDELETE件数検査で成立していた。

INSERT後の同じTokenError伝播とrollbackを検査。実HTTP同時交換には両要求のコード検証後に進むbarrierを追加し、必ず消費競合を通して[200,400]・access/refresh各1行を照合。MCP全48件成功。上記と同じClaude Pro/Geminiのチャットで実差分を再レビューし、高・中0、修正不要。初回の総合チェックは失敗として記録し、修正後の終了チェックを別途実施する。

## ChatGPT実接続（2026-12-16）

作成済み本人用アプリの専用callbackをローカル許可リストへ登録し、invalid_request（Redirect URI not registered）を解消。OAuth要求のproject/scopes/code照合→ローカル承認→Tunnel shimでコード交換→ChatGPT list_cases(default)の実呼出が成功しcases=[]。監査seq10/11のattempt/okと画面を照合、チェーン11件の検証成功。確認チャットと残るlive範囲はPRIVATE_MCP_TUNNEL.md。製品コード変更なし、設定と実接続の検証。
