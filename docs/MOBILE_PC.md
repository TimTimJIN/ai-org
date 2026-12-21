# スマホから本人のWindows PCへ依頼する

個人用ChatGPTで ai-org personal を選び、プロジェクト default と確定済み案件を指定する。新規なら register_case → confirm_case。iPhoneとAndroidで同じアカウントを使用する。端末別の認証や端末の識別は行わない。アプリに連携が表示されない場合はブラウザー版の同じワークスペースで確認する。

## 利用例

> ai-org personal の default で案件一覧を表示して。対象案件で request_pc_task を使い、operation は research、task は {"instruction":"summary","files":["sample.md"]} として1回依頼。新しい request_key を使い、get_job で完了を確認してから成果物の内容を表示して。

アプリ操作には本人のWindowsセッション、操作可能な画面と、ログイン済みのClaude通常チャット、Geminiのチャットモードが必要。ClaudeとGeminiのアプリが止まっている（またはトレイだけにある）ときは、送る前に限り、決まった場所のアプリ（ClaudeはストアアプリのIDを explorer.exe で、Geminiは本人のフォルダーの起動ファイル）を起動・表示する。起動ファイルはOSの署名検証と署名者（Microsoft Corporation／Google LLC）の照合に通ったときだけ使う。本人の入力中と画面ロック中は起動しない。1回の依頼で起動は最大1回。起動したその回は送らず、画面の準備を待ってから送る（待機は約3分まで。超えたら送らずに止まる）。書き込み後の反映待ちでは起動しない。起動した窓は前面に出る。終わった後に元の窓へ戻すよう試みるが、戻せないこともある（その場合は記録に残す）。Geminiでサイドバーが閉じているときは、新規チャットを開くためにメインメニューを1回押すことがある。Claudeの入力欄は行頭の字下げを作り替えるため、字下げの多い長文（コードの差分など）は書き込みの確認が合わず、送らずに止まることがある。PCを施錠できない環境で無人のまま画面ロックを解除しない。スリープ中はPCでの実行ができない。本人の入力や未送信文があれば待機または停止する。エラー時は画面を確認するまで新しいキーで再実行しない。

| 段階 | operation | task と結果 |
|---|---|---|
| A | claude_app、gemini_app、research | それぞれClaude、Gemini、両方に独立依頼。上記JSONの summary は要約、review は点検、brief は本人作成の依頼書に従った原稿作成。connection_check だけでも疎通確認可能 |
| B | codex、claude_code | 自由文または上記JSONの instruction に開発依頼を記入。PC上のCLIが実装案とテストをMarkdownで作成。実行・適用・git操作なし |
| C | browser | example、python、microsoft のいずれか。隔離したEdgeで固定ページの本文を取得。ログイン・フォーム送信なし |
| C | excel、powerpoint | 文字列の二次元配列をJSON文字列で渡す。Excelは各行、PowerPointは各スライドの見出し・本文の組。新しいxlsx、pptxを生成。既存資料や開いているOffice画面の操作なし |

自由文調査は従来の request_research で profile を claude に指定。CLIで作成とレビューを行う。どの操作も外部資料の記載を実行の承認として扱わない。

## 資料と出力

案件フォルダーの pc-input の下に操作名のフォルダーを作り、その送信先に渡してよいと本人が点検した資料のコピーだけを置く。例は pc-input/research/sample.md。research は両社に渡る。UTF-8 の txt、md、csv、py、js、ts、json を最大5件、合計24,000バイト。リンクや階層指定は禁止。秘密情報や未確認の外部文書は置かない。通常チャットのメモリや他の連携機能はアプリの設定に依存する。不要な連携は各アプリで無効にする。アプリの会話履歴に資料が残る場合がある。

ai-orgがファイルを読み、アプリへ本文を渡し、回答を案件の outputs に新規保存する。アプリへの任意フォルダー権限は追加しない。list_artifacts と get_artifact で同じプロジェクトから取得できる。結果が分割されたら next_offset を使用する。pause_case は次の停止確認で停止し、送信済み処理を取り消せない。resume_case は再送しない。通信失敗時だけ同一入力・同一キーで再照会する。

## 管理者向け

- Windowsで requirements-lock.txt を導入し、本人専用のSecure MCP Tunnel、127.0.0.1、単一の登録済みクライアントを使う。公開プロキシ不可。本人アカウント、Windows本人、端末管理者、インストール済みソフトを信頼する。端末やログイン済みアカウントを共有しない。
- クライアントの scopes に pc:run を追加し、設定のトップレベルに次の例を置く。不要な操作は除く。従来のClaude CLI調査にも本人の保存済み契約ログインを使う場合のみ対象の profiles 設定で use_saved_login を true にする。

    {"pc":{"client":"ai-org-default","operations":["claude_app","gemini_app","research","codex","claude_code","browser","excel","powerpoint"]}}

- サーバー再起動後、ChatGPTで再接続する。manage.py の pending と本人のブラウザーで要求、クライアント、対象、コールバック、範囲を照合する。approve に --request、--project、--code と --pc を指定する。従来の5権限すべてとローカルの明示承認が必要。従来の認可には追加権限が付かない。更新を含む認可の有効期間は発行から最大7日。再接続時はPCで再承認する。
- 監査で pc.approve、依頼、開始、成果物登録、終了を確認する。認可を失効させるには manage.py の revoke-client を使用する。PC連携を撤去する場合は pc 設定と pc:run を同時に外し、再起動する。
