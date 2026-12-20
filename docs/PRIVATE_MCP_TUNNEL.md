# ai-orgの個人用Secure MCP Tunnel

更新: 2026-12-20 / Codex

利用者指示：外部へ一般公開せず、本人だけが使える非公開接続にする。ChatGPTで実際にツールを呼べるまで設定完了と扱わない。

## Windowsの本人ログオン時の自動起動（2026-12-20）

このPCではタスク「ai-org personal MCP」が本人の対話ログオン時に通常権限で動く。ログオン前は起動しない。タスクの状態が Ready でも、サービスの稼働は別途確認する。タスクを無効化すると次回以降の自動起動を停止できる。稼働中のプロセスは停止しない。

- 本人と SYSTEM だけがアクセスできる端末固有の設定は Git の外にある。`%LOCALAPPDATA%\ai-org\mcp\secure-tunnel\Start-PrivateMcp.ps1` が rc.6 のサーバー、続いて非公開 Tunnel を起動する。バージョン、プロファイル、ポートの変更時はこの設定も見直す。
- 起動時に本人 SID、設定、待受アドレス、所有プロセス、ヘルスチェックを照合する。起動済みなら再利用する。トンネルの接続失敗時は15秒間隔で最大10回再試行する。常時監視や OAuth の無期限化は行わない。
- 同じフォルダーの startup-status.txt に最後の起動結果が残る。両サービス停止からのタスク実行、再実行、初回に例外を入れた再試行を確認した。PC の再起動自体は未実施。
- Windowsアプリの通常チャットにアプリ連携から送信し、get_registration と同一キーによる register_case の再送を確認した。両方で同じ下書きの状態を確認し、案件確定は行っていない。

## ChatGPTから登録できない場合（rc.6 で復旧確認）

1. 監査に register_case の attempt がない場合は、まず PC で MCP と Tunnel の両方の稼働を確認する。停止していたらタスク「ai-org personal MCP」を実行し、startup-status.txt の日時と ready を確認する。
2. 再認証が必要なら、ChatGPT のプラグイン設定で ai-org personal の接続済みアカウントから「再接続」を選ぶ。自分で始めた要求だけをブラウザーのコード、対象プロジェクト、権限、登録済みコールバックと照合してローカル承認する。
3. 同じ設定画面の「ツールを更新」を実行する。旧一覧には confirm_case が含まれていない。詳細で register_case と confirm_case の両方を確認する。
4. この環境の project_id は default。register_case が返した draft_id は get_registration と confirm_case に使う。確定が必要な場合だけ confirm_case を呼び、返された case_id で get_progress を呼ぶ。再送時は同じ入力と request_key を使う。既存のローカル案件は自動共有されない。

2026-12-20 に ChatGPT からテスト用下書きを登録し、get_registration で pending_local_confirmation を確認した。テスト下書きは未確定のまま。監査上、別の未登録案件への get_progress は失敗している。

## ChatGPT実呼び出しの結果（2026-12-16）

接続成功。利用者が作成したai-org personalのOAuth開始でinvalid_requestが表示された原因は、ChatGPT専用callbackがローカルclientの許可リストに未登録だったこと。作成済みアプリの専用callbackだけを登録し、設定検証・原子的置換後、実プロセスを照合してMCPを再起動した。ワイルドカード、任意callback、認証省略は追加していない。

ChatGPTから改めて接続開始し、default/5 scopes/ブラウザー本人確認コードとpending要求を照合してローカルCLIで承認。Tunnel shim経由のコード交換が成功し、ChatGPT画面の「アプリの接続を続行する」が解消した。

「チャットで試す」からlist_cases(project_id="default")を1回実行し、`{"cases":[]}`を確認。ローカル監査もai-org-default/default/list_casesのattempt(seq10)とok(seq11)が一致し、監査チェーン検証成功。試験で業務書き込みは0件。空配列は確認済み共有案件が0件という意味で、接続失敗ではない。

確認チャット：https://chatgpt.com/c/6b21e9d0-ea80-83e8-88c6-07b6fff3f965

案件outputs/mcp-chatgpt-live-evidence.jsonに秘密値を含めない証跡を保存。Git外connection.jsonのchatgpt_tool_call_verified=trueを設定。今回の修正はローカル設定のみで、製品コードはrc.3のまま。全273件の自動試験は前回finishで成功済み、今回の終了時にも実施する。

残る確認範囲：15分経過後のrefresh、接続解除時のrevoke、登録/調査/停止再開/成果物のChatGPT live一連試験は今回未実施。各機能の隔離自動試験とは区別する。PC再起動後の自動起動は未設定で、MCPサーバーとTunnelクライアントの稼働が必要。

利用時はChatGPTでai-org personalを指定し、project_idは現在defaultを使う。既存案件を見せるにはローカルでその案件だけをbind-caseし、成果物はpublishしたものだけを取得する。案件は自動で全共有されない。追加プロジェクトの分離には別client/projectの設定が必要。

## 現在の接続検証（2026-12-16）

- 本人がキーをDPAPI保存し、Read/Useキーで公式API認証成功。組織・workspaceが各1件で本人限定の設定と一致。doctorの必須項目はすべて成功、managed runtimeはprocess_running/healthy/ready=true。
- ローカルHTTPのOAuth経路登録には公式設定HARPOON_ALLOW_PLAINTEXT_HTTP=trueが必要。これはclient全体の設定なので、登録された7経路がすべて127.0.0.1:8766だけであることを確認。外向きcontrol planeはHTTPS、公開cloudflaredは無効。
- OAuth metadata末尾/の307をHarpoonが拒否するため、ai-org側に同じSDK handlerの末尾/別名を追加。転送先の制限や認証を緩めない。ChatGPT実認証・tool callはまだ未完了。

- 修正版v0.3.0-rc.2（75294fd）をGitHubへpushして独立clone。配置先で全272件成功、pip check成功。使う版v0.2.5は維持し、MCPサーバーだけrc.2へ切替。旧待受けプロセスの実コマンドを照合して停止し、待受けは引き続きloopbackのみ。
- ChatGPT「プラグイン→追加→カスタム MCP サーバーを追加」でTunnel/OAuthを選択。metadata自動検出が成功し、token URLはTunnel shim、resourceはhttp://127.0.0.1:8766/mcpと完全一致。ユーザー定義client ai-org-default、シークレットなし、scope5件、PKCEで準備。最終アプリ作成とOAuthローカル承認は直前確認の返答待ち。専用callbackは旧固定callbackと異なるため、承認後に許可リストへ正確に登録する。
- Git外Start-Tunnel.ps1はDPAPIキーを子プロセス環境へだけ復号し、公式managed runtimeを再利用/起動して要約状態を表示。profileは秘密の環境参照のみ。元の親環境はfinallyで復元する。PCの自動起動は未設定。ローカルMCPが稼働していることを先に確認する。

- その後の終了チェックで同時認可コード交換の拒否応答500を検出。二重発行は既存の原子的消費で防止されていたが、SDK frozen例外とgenerator context managerが衝突していた。クラス式Transactionへ修正したv0.3.0-rc.3（0867bf2）をpush。確実な競合を通すbarrier試験とrollback試験を追加し、MCP48件成功、配置先の48件も成功後サーバーをrc.3へ切替。Claude/Geminiレビュー高/中0。rc.2の「全272件成功」は配置時点の結果であり、その後の終了チェック失敗を隠さずdocs/MCP_VERIFICATION.mdに記録した。

## 準備時点の記録

- ai-orgは127.0.0.1:8766だけで待受け。公開Cloudflare/SSHトンネルのプロセスなし。有効なOAuth access/refresh tokenと共有案件は0件（準備時点）。
- config/private状態はWindows利用者とSYSTEMだけのNTFS ACL。管理者や同一利用者権限の悪意あるソフトまで排除する境界ではない。
- 公式openai/tunnel-clientのv0.0.23 Windows amd64版をLOCALAPPDATA/ai-org/tools/tunnel-client-v0.0.23へ導入。GitHub release asset digestとダウンロードZIPのSHA256を照合。
- ZIP SHA256：9a6916c05318ec1eca4caeb2b1706e6f888560476633784aa93b887519bc5e36。
- --version、help quickstart、help oauth、runtimes list、profiles listを実行。既存のローカルmanaged runtime/alias/profileなし。トンネルはまだ起動していない。
- 利用者がCometへログイン。PlatformのPersonal組織は本人Owner1名、ChatGPTも同じアカウント/Proであることを画面で確認。作業用IABの未ログイン画面とは別なので、ログインのやり直しを求めない。
- 利用者の直前承認を受けai-org-personalを作成し、Personal組織と個人用ChatGPT workspaceの1件だけを関連付けた。IDの正本はGit外のLOCALAPPDATA/ai-org/mcp/secure-tunnel/connection.json。
- 公式CLI initでai-org-personal profileを保護ディレクトリーへ作成。MCP/healthともloopbackのみ。キー参照はenv:AI_ORG_TUNNEL_CONTROL_KEY。daemonは未起動。
- Runtime API keyは既存0件。作成フォームをOwned by You、Default project、名前ai-org-tunnel-runtime、Restricted/Tunnels Read+Useの2権限だけに準備し、Create secret keyは押していない。
- キーの作成と入力は本人の操作を待つ。Git外のSave-Control-Key.ps1がRead-Host -AsSecureStringで受け取り、Windows DPAPIで暗号化したcontrol-plane-key.dpapiだけを保存する。親ディレクトリーのACLは本人/SYSTEMのみ。キー値を会話に貼らない。
- キー入力補助は、起動するホスト自身の `$PSHOME/Modules/Microsoft.PowerShell.Security` を明示読み込みし、入力前にDPAPI暗号化/復号の自己試験を行う。PowerShell 7からStart-Processで5.1を起動すると、継承したモジュール検索パスによってSecurityの自動読込が失敗する事例を再現したため。`-CheckOnly` は秘密値を要求せず自己試験だけを行い、同じStart-Process経路のWindows PowerShell 5.1とPowerShell 7で成功を確認。既存の保存ファイルは上書きしない。

## 接続後までの確認

1. Platformの個人用organizationとChatGPTの個人用workspaceを照合する。組織に別のメンバーがいる場合、本人限定を別途確認し、組織全員へのアクセスは設定しない。
2. Platform Tunnels画面の既存tunnelと関連organization/workspaceを確認し、適切なものを再利用する。Tunnels Read/Manage（作成者）、Read/Use（実行主体）を確認する。
3. runtime keyは必要なRead/Useだけにする。管理用キーを常駐クライアントに渡さない。新規credentialの作成・入力は利用者が行い、キー値を会話・コマンド引数・設定・ログへ書かない。環境変数/OS保護された秘密参照を使う。
4. 同じtunnel_idを使って公式CLIのinit/doctor --explainを行う。health listenerもloopbackのみ。許可されたOpenAI宛のoutbound HTTPSとローカルMCP宛だけを使う。
5. 長期稼働は公式runtimes connect/status --jsonでprocess_running/healthy/readyを確認する。起動しただけを接続成功としない。
6. ChatGPTの個人用custom MCP設定でConnection: Tunnelを選択し、同じtunnelを関連付ける。アプリの本人限定範囲とMCP側の認証/案件ACLを確認する。
7. 最初は案件共有0件のlist_casesなど安全な読取をChatGPTから呼ぶ。ChatGPT画面の結果とローカル監査を照合し、本人以外に共有されていないことを確認する。案件登録・調査・停止の試験には隔離した試験案件を使う。

## 認証の注意点

Tunnelの接続認証とai-orgの認証は別。localhostのOAuth token endpointへOpenAIクラウドが直接到達できるとは扱わない。公式のOAuth metadata/shim仕様を確認し、既存の匿名拒否や案件ACLを外さずに構成する。未確認の認証方式へ自動切替しない。

## 正式資料

- https://developers.openai.com/api/docs/guides/secure-mcp-tunnels
- https://github.com/openai/tunnel-client/blob/master/docs/onboarding.md
- https://platform.openai.com/settings/organization/tunnels
- https://chatgpt.com/plugins

追加のモデルAPI課金は行わない。公開URLへの切替やWindows受信ポート開放は今回の範囲に含めない。
