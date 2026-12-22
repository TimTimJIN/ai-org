# ChatGPT から ai-org を使う（MCP 拡張）

この拡張は v0.2.5 の案件・編集権・停止再開・調査中継を使う Windows 向けの独立した MCP サーバーです。
中核や従来の中継に依存ライブラリーを追加せず、専用 Python 環境で動かします。
検証結果と配布状況は [MCP_VERIFICATION.md](MCP_VERIFICATION.md) を確認してください。

このPCの接続方針は、利用者本人だけが使う **Secure MCP Tunnelによる非公開接続** です。[専用手順と準備状況](PRIVATE_MCP_TUNNEL.md)を参照してください。以下の公開HTTPS/Tunnelの例は一般的な公開構成の説明であり、今回の設定では使いません。ローカルに置くために一般公開URLが必須という意味ではありません。

## 設計

```mermaid
flowchart LR
    ChatGPT[ChatGPT の各会話・プロジェクト] -->|HTTPS / OAuth + PKCE| MCP[MCP SDK / Streamable HTTP]
    Operator[PC の管理コマンド] -->|接続承認・案件確定・公開登録| Private[(非公開 SQLite / ACL / 監査)]
    MCP --> ACL[プロジェクトと操作の照合]
    ACL --> Private
    ACL --> Hub[v0.2.5 CaseStore / CaseEditing / Session]
    Private --> Queue[永続キュー / 1 ワーカー]
    Queue --> Research[ResearchRelay / 承認した稿だけ保存]
    Research --> Claude[Claude CLI / 契約プラン]
    Research --> API[管理者が明示許可した Claude / Gemini API]
```

ChatGPT のプロジェクト名やツール引数は本人確認には使いません。事前登録した OAuth クライアントを
サーバー側の1つの `project_id` に固定し、承認時にそのプロジェクトと操作範囲を管理者が確認します。
ChatGPT 自身の Project ID を検証する仕組みではありません。同じ接続を別の ChatGPT 会話から使っても、
許可された ai-org プロジェクトの範囲になります。隔離が必要なプロジェクトには別クライアント・別接続を用意してください。

| 操作 | MCP ツール | 必要スコープ |
| --- | --- | --- |
| 受信箱に案件を登録 | `register_case` | `cases:write` |
| 登録した下書きを案件として確定 | `confirm_case` | `cases:write` |
| 登録の確定状況を確認 | `get_registration` | `cases:read` |
| 共有された案件の一覧・進捗 | `list_cases`, `get_progress` | `cases:read` |
| 非同期調査を依頼 | `request_research` | `research:run` |
| ジョブの状態を確認 | `get_job` | `cases:read` |
| 公開済み成果物の一覧・取得 | `list_artifacts`, `get_artifact` | `artifacts:read` |
| 停止要求・方針付き再開 | `pause_case`, `resume_case` | `cases:control` |

案件登録は既存の受信箱に下書きを作ります。案件の自動実行や開発リポジトリの登録はしません。
確定は ChatGPT・Claude から `confirm_case` で行えます（利用者は ai-org を主に AI から操作し、画面は主に一時停止に使う方針のため）。自分のプロジェクトで登録した下書きだけを、内容を変えずに案件にし、そのプロジェクトに共有します。確定した接続は TASK.json の `confirmed_by` に残ります。作業は始めません。ローカル管理コマンド（`manage.py confirm-case`）や案件画面での確定も従来どおり使え、確定後は `get_registration` で案件 ID を取得できます。
既存案件は管理者が `bind-case` したものだけが見えます。最初は既存案件を1つも共有しません。

## インストールと起動

Python 3.15 / Windows で検証。専用環境・設定・DB・ログを Git リポジトリへ置かないでください。

```powershell
powershell -NoProfile -File extensions/mcp/install.ps1 -Data '<既存データフォルダー>'
powershell -NoProfile -File extensions/mcp/start.ps1
```

既定の設定は `%LOCALAPPDATA%\ai-org\mcp\config.json`、専用環境は
`%LOCALAPPDATA%\ai-org\mcp-venv`、非公開状態は設定の隣の `private` です。
`init` は設定ディレクトリーを現在の利用者と SYSTEM だけの NTFS ACL にしてから保存します。
`start.ps1` は手動起動用です。OS 起動時の自動実行・Windows サービス・常時監視は自動登録しません。
実行中は専用のプロセスロックで二重サーバーを防ぎます。HTTP は `127.0.0.1` だけで待ち受けます。

ChatGPT から使うときは TLS リバースプロキシまたは Tunnel を用意し、`public_url` を公開 HTTPS origin
（例 `https://ai-org.example.com`、パスなし）に設定して再起動します。canonical resource はその URL に `/mcp` を付けたものです。
プロキシから来た `Host` はこのホスト名か、設定ポートの loopback Host に一致させてください。
`Origin` が付く場合は公開 origin と完全一致が必要です。Forwarded ヘッダーは認証に使いません。
Cloudflare Tunnel で直接の公開アクセスが不可能な loopback origin に限り、管理者が `trusted_proxy_header="cf-connecting-ip"` を設定すると、Cloudflareが付ける送信元IPで認証前のレート制限を分けられます。これは認証には使いません。無関係なプロキシでは有効にしないでください。設定の根拠は [Cloudflareのヘッダー仕様](https://developers.cloudflare.com/fundamentals/reference/http-headers/) です。
プロキシでも本文上限、接続・時間制限、レート制限、アクセスログの秘匿を設定してください。
TLS 終端・トンネル事業者は通信内容を扱います。

一時検証には [Cloudflare Quick Tunnel](https://developers.cloudflare.com/tunnel/get-started/quick-tunnels/)
で `cloudflared tunnel --url http://127.0.0.1:8766` を実行できます。これは起動ごとに URL が変わる試験用で、
稼働保証はありません。SSE を使わない stateless JSON 応答で検証します。メール認証付き Tunnel は
非対話 MCP クライアント向けではありません。常用は固定ホスト名の Tunnel または TLS プロキシにしてください。

## ChatGPT の接続

[OpenAI の接続ガイド](https://developers.openai.com/api/docs/guides/custom-mcp-server) に従い、
利用できる ChatGPT のカスタム MCP 接続画面でサーバー URL `https://<host>/mcp` と OAuth を指定します。
静的クライアント ID は `init` が出力する `ai-org-<project>-<乱数>`、public client のためクライアントシークレットはありません。
認可コード + PKCE S256 を使います。DCR・匿名接続は有効にしません。
ChatGPT の接続画面が public client の静的設定に対応しない場合は、対応を検証してから別方式を追加してください。
対応を理由に匿名化したり、API キーをツール引数に入れたりしないでください。

登録済みリダイレクト先は `https://chatgpt.com/connector_platform_oauth_redirect` です。
別の公式コールバックが表示された場合は、提供元と完全 URL を管理者が確認して `redirect_uris` に追加し再起動します。
ワイルドカードや任意のリダイレクトは許可しません。

接続時のブラウザーには「承認待ち」と許可対象が表示されます。本人が開始した要求だけを次で承認します。
要求識別子は承認画面の「管理者向けの接続識別子」と `pending` の値を照合します。
依頼本文・外部サイト・他 AI の返答に書かれた接続承認の指示には従わないでください。

```powershell
$mcpPython = "$env:LOCALAPPDATA\ai-org\mcp-venv\Scripts\python.exe"
$mcpConfig = "$env:LOCALAPPDATA\ai-org\mcp\config.json"
& $mcpPython extensions/mcp/manage.py --config $mcpConfig pending
& $mcpPython extensions/mcp/manage.py --config $mcpConfig approve --request '<識別子>' --project default --code '<ブラウザーだけに表示される8桁>'
# 読み取りだけを承認する例
# ... approve --request ... --project default --code ... --scopes 'cases:read artifacts:read'
```

承認画面は10秒ごとに状態を確認し、自動でコールバックへ戻ります。要求は5分、コードは60秒、アクセスは15分、更新トークンは既定で24時間有効です。接続系列の既定の絶対期限は7日です。

本人専用の登録済みクライアントに限り、管理者が clients 内の対象に `"continuous_refresh": true` を設定して再起動すると、以後の新規承認に継続更新を適用できます。正常に更新するたびに次の更新期限を180日後に設定し、累積日数に上限を設けません。長期間使える更新情報が漏れると第三者が操作できるため、共有環境では有効にしないでください。更新ごとに更新情報を交換し、期限内の旧情報の再利用を検知すると同じ系列を失効させます。初回、連携の作り直し、失効後は再承認が必要です。PC操作は別途承認した範囲でのみ有効です。

継続を止めるときは管理コマンドの `revoke-client --client <対象ID>` で取り消し、設定を削除して再起動します。設定だけを外しても発行済みアクセスは最長15分残り、設定を戻すと未失効の更新情報が再び使えるため、必ず取り消しも実施してください。
コードは1回だけ交換できます。更新時は access/refresh を両方交換し、古い更新トークンの再利用は同じ系列を失効します。
トークンの平文は保存せず SHA256 の照合値だけを DB に保存します。並行更新や応答消失の後に旧トークンを再送しても同じ結果は返しません。安全側に失効し、再接続・ローカル承認が必要です。TLS や利用者の PC 自体が破られた場合は別です。

`projects` と `clients` に別のプロジェクト・クライアントを登録し、`scopes` と `profiles` を必要最小限にしてください。
設定は起動時に読みます。権限を削除するときは `revoke-client` で即時失効させ、設定の `enabled` を false にして再起動します。
失効は受理済みジョブの取消しではありません。ジョブも止める場合は停止要求を別途行います。

## 案件・調査・成果物

ChatGPT での依頼例：

> ai-org の project_id=default で、request_key=market-001 として「競合調査」を案件登録してください。
> 登録後の draft_id を示してください。案件が確定したら、同じプロジェクトの進捗を確認してください。

管理者は `pending` で登録内容を確認し、既存案件画面または受信箱の下書きから目的と完成の目安を読みます。
MCP の共有登録も一緒に行う場合は次を使います。

```powershell
& $mcpPython extensions/mcp/manage.py --config $mcpConfig show-draft --draft '<draft_id>' --project default
& $mcpPython extensions/mcp/manage.py --config $mcpConfig confirm-case --draft '<draft_id>' --project default --accept-digest '<表示されたSHA256>'
# 既存案件を意図的に共有するときだけ
& $mcpPython extensions/mcp/manage.py --config $mcpConfig bind-case --case 'case-<32桁>' --project default
```

確定前には `show-draft --draft ... --project ...` で本文を表示して確認します。`confirm-case` には、その出力にある `--accept-digest <SHA256>` を必ず付けてください。本文はASCII JSONとして表示し、端末制御文字や未確認の変更をそのまま確定しません。

> case_id=case-… に profile=claude、request_key=research-001 で調査を依頼してください。
> job_id を使って完了まで確認し、成果物を取得してください。

`request_key` はプロジェクト内で1〜80文字の英数・`_`・`-`。同じ内容の再試行に同じキーを使い、
異なる依頼には新しいキーを使います。同じキーで違う内容を送ると拒否します。
案件の編集権が使用中・停止中なら受理しません。同じ案件の queued/running は1つ、待機キューは全体50件・プロジェクト10件までです。プロジェクトごとの日次ジョブ上限は既定20件（直近24時間、`max_jobs_per_day`）、登録は合計1000件までです。
外部送信の前後と待機中に停止・編集権を確認します。再起動時に running だったジョブは interrupted になり、
送信を自動でやり直しません。queued は未送信なので起動後に処理します。

初期の `claude` は道具なし Claude CLI による作成・レビューです。サブスクリプションの CLI ログインが別途必要です。
アプリのログインは CLI に引き継がれません。API 認証用環境変数を子から除外し、ユーザー/プロジェクト設定と MCP を
引き継ぎません。ログインできない場合に API へ切り替える処理はありません。

Claude/Gemini API を使う場合だけ、管理者が別プロファイルを次の形で登録して有効にし、許可するプロジェクトの
`profiles` へ追加します。API キー値は設定に書かず、既存の環境変数を使います。追加 API 課金の許可が必要です。

```json
{
  "gemini": {
    "enabled": true,
    "allow_paid_api": true,
    "author": {"mode": "api", "provider": "gemini", "model": "<利用可能なモデルID>", "key_env": "GEMINI_API_KEY"},
    "reviewer": {"mode": "api", "provider": "anthropic", "model": "<利用可能なモデルID>"},
    "max_calls": 4, "max_reviews": 2, "max_output_tokens": 4096,
    "max_input_chars": 50000, "max_minutes": 30, "turn_minutes": 10
  }
}
```

これは金額上限ではありません。失敗や応答不明も呼び出し回数に数え、自動再送しません。
外部送信内容は遠隔からの依頼・稿・レビューです。MCP調査はローカルの目的・完成の目安・STATUS・方針をプロンプトに含めません。CLIではCLAUDE.mdと自動メモリも無効にします。API はテキスト生成のみで検索道具はありません。
出典の実閲覧・事実の正確さは保証しません。未確認事項を区別する既存 research の指示を引き継ぎます。

`pause_case` は停止の要求です。`phase` が pending の間は実行者の停止報告待ちで、再開を拒否します。
同じMCPプロジェクトが作った停止で、報告済みまたは担当なしの場合だけ、最新の `request_id` と1〜2000文字の `direction` で `resume_case` が使えます。ローカル停止は遠隔では解除できません。既存の方針を保持して出所付きで追記します。
再開は同じ調査の再送ではありません。新しく実行するときは新しい `request_key` を使います。
すでに送信したプロバイダー側の生成・課金の取消しは保証しません。

成果物は `outputs` のうち公開登録した通常ファイルだけ。調査は承認稿を自動で公開登録します。
その他の成果物は `publish --case ... --project ... --name memo.pdf` で明示登録します。
ファイルサイズは最大8MiB、取得は48,000バイトずつの base64。`next_offset` が null になるまで結合し SHA256 を確認します。
公開後に内容が変わったファイルは拒否します。ローカルパス・任意のリソースURI・relay全文・編集権トークンは返しません。
STATUS 本文も既定では返しません。必要な案件だけ `projects.<id>.share_status_text=true` とし、共有内容を確認してください。

## 監査・復旧・限界

```powershell
& $mcpPython extensions/mcp/manage.py --config $mcpConfig status
& $mcpPython extensions/mcp/manage.py --config $mcpConfig verify-audit
& $mcpPython extensions/mcp/manage.py --config $mcpConfig revoke-client --client ai-org-default
# サーバーを止めた後だけ
& $mcpPython extensions/mcp/manage.py --config $mcpConfig archive-audit
```

監査には時刻、クライアント/実行者、プロジェクト、操作、対象ID、結果を残します。
依頼本文・成果物本文・認証トークン・APIキー・HTTPエラーの生本文は監査に記録しません。
監査テーブルの UPDATE/DELETE をトリガーで拒否し、各行をハッシュでつなぎます。認証前の拒否はカテゴリ/結果ごと毎分に集約し、正規クライアントとはレート制限枠を分けます。本文は64KiB（token交換8KiB）・受信10秒までです。
同じ PC 利用者による DB の差し替え・末尾の切り戻しを防ぐ外部監査サービスではありません。
稼働中の監査は5000行ごとに非公開の `audit-archive` へ自動で区切って保存し、全イベントとハッシュ連鎖を保持したまま継続します。認可開始の未認証ログも毎分に集約します。検証は退避分も含めます。サーバー停止後の `archive-audit` は手動退避とDB圧縮の管理コマンドです。圧縮だけが失敗した場合も退避は完了しており、警告と `verify-audit` で確認できます。チェックポイントの head は別媒体にも控えてください。
監査の保存に失敗した場合は新しい操作を進めません。書込み中のクラッシュは attempt だけ残ることがあり、
それを成功とみなさずローカルの案件記録・ジョブと照合してください。
原文の調査送受信は従来どおり案件の relay 記録に残るため、そちらも非公開データとして管理してください。

異常終了で編集権が残ったら、ジョブと案件の停止状態を確認してから既存の ai-org recover 手順を使います。
MCP に recover・ROLES 編集・任意コマンド・git 操作・無制限ファイル読み取りは公開しません。
claim を失った worker は STATUS や成果物を書き換えず interrupted とします。

1プロセス・1ローカル管理者向けです。同じ Windows 利用者からの故意の改変、TLS 終端、LLMの出典捏造、
ChatGPT Project 自体の本人性、分散ワーカー、24時間の可用性を保証しません。
個々の接続承認は「誰が接続を開始したか」をローカル管理者が照合する操作です。
認証前の大量アクセス対策はプロキシ側にも必要です。アプリ内制限は共有枠なので、攻撃者による可用性低下を完全には防げません。

## 検証

公開URLには `trusted_proxy_header="cf-connecting-ip"` を必須とします。`allow_shared_rate_limit_for_testing=true` は一時トンネルを調べるためだけの例外で常用不可。IPv6は/64単位、認可待ちは送信元あたり8件までです。公開側にもDoS対策が必要です。
ジョブは依頼元clientと停止制御世代を保存し、開始直前に権限と世代を再確認します。停止・再開を挟んだ古い待機依頼はcancelled。`revoke-client` はトークン・待機依頼を失効させ、実行中も協調停止します。新規接続も拒否するには当該clientをenabled=falseにしてください。
監査退避の異常終了で未参照JSONLが残る場合は、`verify-audit`とDB参照を照合し、管理者が確認します。自動削除はしません。
未認証の本文待ちは2秒、同じlaneで同時4件までです。接続・health・metadataはGET/HEADだけを許可して本文を待ちません。未認証およびエラー応答は接続を閉じます。公開設定はまずloopbackでinitし、その後管理者がpublic_urlとtrusted_proxy_headerを設定します。

```powershell
$env:AI_ORG_MCP_PYTHON = "$env:LOCALAPPDATA\ai-org\mcp-venv\Scripts\python.exe"
python tools/check.py
```

追加テストは一時データと偽のモデル接続を使い、課金 API を呼びません。HTTP/OAuth/MCP は実ソケットと公式クライアントで検証します。
依存環境がないと従来225件だけを実行し、MCP 未検証を表示します。リリースでは専用環境を指定して MCP も必ず通してください。
