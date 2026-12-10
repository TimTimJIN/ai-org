"""利用者が端末から起動するネイティブ実機確認。APIは使わない。"""
import argparse
from datetime import date
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
from threading import Thread
import time

REPO = Path(__file__).resolve().parents[1]
INSTALLED = Path(os.environ['LOCALAPPDATA']) / 'ai-org' / 'v0.2.3'
WORK_COMMAND = INSTALLED / 'hub' / 'ai_org.py'
sys.path.insert(0, str(INSTALLED / 'hub'))
from workspace_hub import CaseStore

TASK = ('日本の小規模WordPress制作会社向けにGoogle検索広告とMeta広告を比較する。'
        '本文1000〜1500字程度の一枚。料金の決まり方、キャンペーンの適用条件、'
        '確認日、一次情報URLを本文の文字列で示し、未確認事項を明記する。'
        '閲覧できない資料を確認済みと書かない。広告出稿・申込み・ファイル操作はしない。')


def events(case):
    found = []
    for path in sorted((case / 'relay').glob('*/events.jsonl')):
        # 書き込み中の最後の行は次の読み取りに回す。
        found.extend(json.loads(line) for line in path.read_text(encoding='utf-8').splitlines(keepends=True)
                     if line.endswith('\n'))
    return found


def wait_stopped(process, limit=110):
    try:
        return process.wait(timeout=limit)
    except subprocess.TimeoutExpired:
        # UI呼出しの最大90秒を超えても止まらない場合は試験失敗。再送・再実行しない。
        process.terminate()
        process.wait(timeout=15)
        raise RuntimeError('停止後も終了しませんでした。試験を中断しました。ログを確認してください。')


def run_stage(root, env, titles, stage, reports):
    store = CaseStore(root / 'cases')
    case_id = store.create('ネイティブ実機確認 ' + stage, TASK,
                           'APIを使用せず、承認稿のみ保存。停止・下書き保護を確認。', alternate=False)['id']
    case = store.folder(case_id)
    token_file = root / (stage + '.token')
    lifecycle = case / 'lifecycle.log'
    result = {'stage': stage, 'case': str(case), 'mode': 'app', 'completed': False,
              'chatgpt_title': titles[0], 'claude_title': titles[1]}
    reports.append(result)
    process = None
    stopped = False

    def request_stop():
        nonlocal stopped
        subprocess.run([sys.executable, str(REPO / 'extensions/relay/relay.py'),
                        'stop', '--case', case_id], env=env, cwd=REPO, check=True)
        stopped = True
        # 正式stopが成功した直後の記録。停止後にsendが増えたかを比較する。
        result['events_at_stop'] = len(events(case))
        result['stop_requested'] = True

    with lifecycle.open('w', encoding='utf-8') as life:
        subprocess.run([sys.executable, str(WORK_COMMAND), 'start', '--case', case_id,
                        '--agent', 'Codex native manual smoke', '--token-file', str(token_file)],
                       env=env, cwd=REPO, stdout=life, stderr=subprocess.STDOUT, check=True)
        try:
            command = [sys.executable, '-u', str(REPO / 'extensions/relay/relay.py'), 'research',
                       '--mode', 'app', '--case', case_id, '--token-file', str(token_file),
                       '--task', TASK, '--chatgpt-title', titles[0], '--claude-chat-title', titles[1],
                       '--max-reviews', '3', '--turn-minutes', '3', '--max-minutes', '15']
            print('\n試験:', stage, '\n記録:', case, flush=True)
            with (case / 'console.log').open('w', encoding='utf-8') as log:
                process = subprocess.Popen(command, env=env, cwd=REPO, stdout=subprocess.PIPE,
                                           stderr=subprocess.STDOUT, text=True, encoding='utf-8', errors='replace')
                def show_output():
                    for line in process.stdout:
                        log.write(line)
                        log.flush()
                        print(line, end='', flush=True)
                reader = Thread(target=show_output, daemon=True)
                reader.start()
                if stage == 'normal':
                    print('接続確認を開始します。待機や停止理由はこの端末に表示します。専用チャットの入力欄は触らずお待ちください。', flush=True)
                    deadline, seen = time.monotonic() + 16 * 60, 0
                    while process.poll() is None:
                        recorded = events(case)
                        for event in recorded[seen:]:
                            if event['kind'] == 'send':
                                print('送信準備:', event.get('to', ''), '（送信完了はまだ未確認）', flush=True)
                            elif event['kind'] == 'reply':
                                print('返答を受信しました。', flush=True)
                        seen = len(recorded)
                        if time.monotonic() >= deadline:
                            request_stop()
                            wait_stopped(process)
                            raise RuntimeError('正常系が全体期限内に終わりませんでした。')
                        try:
                            process.wait(timeout=1)
                        except subprocess.TimeoutExpired:
                            pass
                elif stage == 'draft-protection':
                    print('15秒後に停止します。保護用下書きが変わらず、送信されないかを見てください。', flush=True)
                    deadline = time.monotonic() + 15
                    while process.poll() is None and time.monotonic() < deadline:
                        time.sleep(0.25)
                    request_stop()
                    wait_stopped(process)
                else:
                    input('ChatGPTに依頼が送信され、生成が始まったら、この端末へ戻りEnter（停止）。\n')
                    if process.poll() is not None:
                        raise RuntimeError('停止前に中継が終了しました。この停止試験は未確認です。')
                    request_stop()
                    wait_stopped(process)
                reader.join(timeout=5)
                if reader.is_alive():
                    raise RuntimeError('出力の読み取りが終わりません。記録を確認してください。')
            recorded = events(case)
            result.update(exit_code=process.returncode, completed=True,
                          final_files=[str(p) for p in (case / 'outputs').glob('research-*.md')],
                          api_events=sum(e['kind'] in ('api_config', 'api_usage') for e in recorded),
                          running_lock_remaining=(case / 'relay/RUNNING').exists())
            result['send_events_after_stop'] = (sum(e['kind'] == 'send'
                for e in recorded[result['events_at_stop']:]) if stopped else None)
            if stage == 'normal' and process.returncode != 0:
                result.update(checks_passed=False, operator_observation='正常系が停止したため成功確認を求めず終了',
                              stop_reason=next((e.get('reason', '') for e in reversed(recorded) if e['kind'] == 'stop'),
                                               'console.logを確認してください'))
                print('正常系は成功していません。停止理由:', result['stop_reason'], flush=True)
                return False
            if stage == 'normal':
                result['operator_observation'] = input(
                    '画面と保存稿を確認してください。初稿→レビュー→承認、全文一致なら OK、'
                    '違いがあれば内容を入力（保存先は上の記録/outputs）:\n').strip()
            elif stage == 'draft-protection':
                result['operator_observation'] = input('下書きが同じまま残り、送信もなければ OK、違えば内容を入力:\n').strip()
            else:
                result['operator_observation'] = input('停止後に追加送信がなく、終了したら OK、違えば内容を入力:\n').strip()
            result['checks_passed'] = (
                result['operator_observation'].upper() == 'OK' and result['api_events'] == 0
                and not result['running_lock_remaining']
                and (process.returncode == 0 and len(result['final_files']) == 1 if stage == 'normal'
                     else process.returncode != 0 and not result['final_files']
                     and result['send_events_after_stop'] == 0))
        finally:
            if process is not None and process.poll() is None:
                try:
                    request_stop()
                finally:
                    wait_stopped(process)
            (case / 'STATUS.md').write_text(
                f'# 実機確認\n更新: {date.today().isoformat()}\n\n'
                + json.dumps(result, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')
            subprocess.run([sys.executable, str(WORK_COMMAND), 'finish', '--case', case_id,
                            '--token-file', str(token_file)], env=env, cwd=REPO,
                           stdout=life, stderr=subprocess.STDOUT, check=True)
    return result['checks_passed']


def main():
    parser = argparse.ArgumentParser(description='利用者が起動するアプリ接続の実機確認。API選択不可。')
    parser.parse_args()
    if not sys.stdin.isatty():
        raise SystemExit('対話端末から利用者が実行してください。')
    if not WORK_COMMAND.is_file():
        raise SystemExit(f'使う版の作業コマンドがありません: {WORK_COMMAND}')
    print('ChatGPTデスクトップの通常チャットとClaudeデスクトップの通常Chatに、専用の既存会話を用意してください。')
    print('両アプリともチャット画面を表示し、入力欄を空にしてください。Codeモードは使いません。')
    print('入力するのはサイドバー/画面上部の実際の会話名です。会話に名前の文を送信しても、会話名は一致しません。')
    titles = (input('ChatGPTの専用会話名: ').strip(), input('Claudeの専用会話名: ').strip())
    if not all(titles):
        raise SystemExit('会話名が空なので実行しません。')
    print('送信先: ChatGPT =', repr(titles[0]), '/ Claude Chat =', repr(titles[1]))
    root = Path(tempfile.mkdtemp(prefix='ai-org-native-smoke-'))
    (root / 'cases').mkdir()
    env = dict(os.environ, AI_ORG_DATA=str(root), PYTHONIOENCODING='utf-8')
    # appを明示し、さらに試験の子環境からキーを除外。ユーザー環境は書き換えない。
    env = {k: v for k, v in env.items() if not k.upper().endswith(('API_KEY', 'AUTH_TOKEN'))}
    reports = []
    print('証跡フォルダー:', root, flush=True)
    try:
        input('1. 正常系を開始します。両方の入力欄が空ならEnter。')
        if not run_stage(root, env, titles, 'normal', reports):
            print('正常系を通過しなかったため、追加送信をせず終了します。')
            return 1
        input('2-a. ChatGPTの入力欄に「下書き保護テスト・送信しない」と入力し、送信せず端末に戻ってEnter。')
        if not run_stage(root, env, titles, 'draft-protection', reports):
            print('下書き保護を通過しなかったため、追加送信をせず終了します。')
            return 1
        input('2-b. ChatGPTの保護用下書きだけを手で消し、両方の入力欄が空ならEnter。生成中の停止を確認します。')
        return 0 if run_stage(root, env, titles, 'stop-while-waiting', reports) else 1
    except (KeyboardInterrupt, OSError, ValueError, RuntimeError, subprocess.SubprocessError) as error:
        print('中断:', str(error))
        return 1
    finally:
        (root / 'result.json').write_text(json.dumps(reports, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')
        print('記録を保存しました:', root / 'result.json')
        print('このチャットに「終わった」と、表示された不具合があればその内容を知らせてください。キーやトークンの転記は不要です。')


if __name__ == '__main__':
    sys.exit(main())
