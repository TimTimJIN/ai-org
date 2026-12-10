"""APIは偽通信に差し替え、既定の非使用・上限・秘密・承認境界を検証する。"""
import json
from pathlib import Path
from threading import Event
from types import SimpleNamespace
import unittest
from unittest.mock import patch

from api_adapter import API_CONTEXT, ApiAdapter, ApiBudget, HttpFailure, NoRedirect
from relay import CHATGPT, CLAUDE_CHAT, RelayStopped
from research import API_OPTIONS, ResearchRelay, build_research_adapters
import test_research as fixtures


ENV = {"ANTHROPIC_API_KEY": "FAKE_ANTHROPIC_SECRET", "GEMINI_API_KEY": "FAKE_GEMINI_SECRET",
       "JIN_STRATEGY_GEMINI_API_KEY": "FAKE_OTHER_PROJECT_SECRET"}


def response(provider, text="全文", finished=True):
    if provider == "anthropic":
        return {"stop_reason": "end_turn" if finished else "max_tokens", "content": [{"type": "text", "text": text}],
                "usage": {"input_tokens": 12, "output_tokens": 8, "unknown": "do not log"}}
    return {"candidates": [{"finishReason": "STOP" if finished else "MAX_TOKENS",
                            "content": {"parts": [{"text": text}]}}],
            "usageMetadata": {"promptTokenCount": 12, "candidatesTokenCount": 8}}


def args(**values):
    defaults = {name: None for name in API_OPTIONS}
    defaults.update(mode="app", chatgpt_title="調査", claude_chat_title="レビュー", no_switch=False, turn_minutes=1)
    return SimpleNamespace(**(defaults | values))


class ApiTests(unittest.TestCase):
    def test_default_app_never_constructs_api_and_does_not_silently_fallback(self):
        with patch("api_adapter.ApiAdapter", side_effect=AssertionError("API must not be constructed")):
            built = build_research_adapters(args())
            self.assertEqual(set(built), {CHATGPT, CLAUDE_CHAT})
            with self.assertRaisesRegex(RelayStopped, "--mode api"):
                build_research_adapters(args(author_provider="gemini"))
        with self.assertRaises(RelayStopped):
            build_research_adapters(args(mode="api", chatgpt_title=None, claude_chat_title=None))

    def test_explicit_api_selection_shares_budget_and_selects_only_named_key(self):
        built = build_research_adapters(args(mode="api", chatgpt_title=None, claude_chat_title=None,
            author_provider="gemini", author_model="test-model", author_key_env="JIN_STRATEGY_GEMINI_API_KEY",
            reviewer_provider="anthropic", reviewer_model="test-model", api_max_calls=2, turn_minutes=5))
        self.assertIs(built[CHATGPT].budget, built[CLAUDE_CHAT].budget)
        self.assertEqual(built[CHATGPT].key_env, "JIN_STRATEGY_GEMINI_API_KEY")
        self.assertEqual(built[CLAUDE_CHAT].budget.max_calls, 2)
        self.assertEqual(built[CHATGPT].timeout, 300)
        self.assertEqual(built[CLAUDE_CHAT].timeout, 300)
        with self.assertRaises(RelayStopped):
            ApiAdapter('gemini', 'test-model', ApiBudget(), env={'JIN_STRATEGY_GEMINI_API_KEY': 'present'}).check()

    def test_provider_payload_authentication_and_usage(self):
        for provider in ("anthropic", "gemini"):
            calls = []
            def transport(url, headers, payload, timeout):
                calls.append((url, headers, payload))
                self.assertNotIn(ENV[adapter.key_env], url + json.dumps(payload))
                return response(provider)
            adapter = ApiAdapter(provider, 'test-model', ApiBudget(), env=ENV, transport=transport, max_output_tokens=77)
            self.assertEqual(adapter.send('依頼', 'author'), '全文')
            url, headers, payload = calls[0]
            self.assertEqual(len(calls), 1)
            if provider == 'anthropic':
                self.assertEqual(headers['x-api-key'], ENV['ANTHROPIC_API_KEY'])
                self.assertEqual(payload['max_tokens'], 77)
                self.assertEqual(payload['system'], API_CONTEXT)
            else:
                self.assertEqual(headers['x-goog-api-key'], ENV['GEMINI_API_KEY'])
                self.assertEqual(payload['generationConfig']['maxOutputTokens'], 77)
                self.assertEqual(payload['systemInstruction']['parts'][0]['text'], API_CONTEXT)
            self.assertEqual(adapter.last_usage, {'input_tokens': 12, 'output_tokens': 8})

    def test_truncation_filters_and_tools_are_not_accepted(self):
        variants = [('gemini', response('gemini', finished=False)),
                    ('anthropic', response('anthropic', finished=False)),
                    ('gemini', {'candidates': [], 'promptFeedback': {'blockReason': 'SAFETY'}}),
                    ('anthropic', {'stop_reason': 'end_turn', 'content': [{'type': 'tool_use'}]})]
        for provider, data in variants:
            with self.subTest(provider=provider, data=data):
                adapter = ApiAdapter(provider, 'test-model', ApiBudget(), env=ENV, transport=lambda *a: data)
                with self.assertRaises(RelayStopped):
                    adapter.send('依頼', 'author')
                if data == response(provider, finished=False):
                    self.assertEqual(adapter.last_usage['output_tokens'], 8)
                    self.assertIn(adapter.last_finish_reason, ('max_tokens', 'MAX_TOKENS'))

    def test_failures_are_sanitized_counted_and_never_retried(self):
        for error in (HttpFailure(401), RuntimeError(ENV['ANTHROPIC_API_KEY'])):
            calls = []
            def transport(*unused):
                calls.append(True)
                raise error
            budget = ApiBudget(max_calls=1)
            adapter = ApiAdapter('anthropic', 'test-model', budget, env=ENV, transport=transport)
            with self.assertRaises(RelayStopped) as caught:
                adapter.send('依頼', 'author')
            self.assertNotIn(ENV['ANTHROPIC_API_KEY'], str(caught.exception))
            with self.assertRaisesRegex(RelayStopped, '上限'):
                adapter.send('依頼', 'author')
            self.assertEqual(calls, [True])
            self.assertEqual(budget.used, 1)
        budget = ApiBudget(max_input_chars=2)
        with self.assertRaisesRegex(RelayStopped, '文字数'):
            ApiAdapter('gemini', 'test-model', budget, env=ENV).send('長い入力', 'author')
        self.assertEqual(budget.used, 0)

    def test_waiting_stop_returns_without_waiting_for_network_and_does_not_retry(self):
        started, release = Event(), Event()
        calls = []
        def transport(*unused):
            calls.append(True)
            started.set()
            release.wait(2)
            return response('gemini')
        def stop(waiting=False):
            if waiting and started.is_set():
                raise RelayStopped('pause requested')
        try:
            with self.assertRaisesRegex(RelayStopped, 'pause requested'):
                ApiAdapter('gemini', 'test-model', ApiBudget(), env=ENV, transport=transport).send('依頼', 'author', stop)
            self.assertEqual(calls, [True])
        finally:
            release.set()

    def test_stop_immediately_before_send_does_not_consume_budget(self):
        checks = []
        def stop(waiting=False):
            checks.append(waiting)
            if len(checks) == 2:
                raise RelayStopped('pause before sending')
        budget = ApiBudget()
        with patch('api_adapter.Thread') as thread:
            with self.assertRaisesRegex(RelayStopped, 'pause before sending'):
                ApiAdapter('gemini', 'model', budget, env=ENV).send('依頼', 'author', stop)
            thread.assert_not_called()
        self.assertEqual(budget.used, 0)

    def test_invalid_destinations_and_key_variables_are_rejected(self):
        for model in ('https://evil.invalid/model', '../../model', ''):
            with self.assertRaises(RelayStopped):
                ApiAdapter('gemini', model, ApiBudget(), env=ENV)
        with self.assertRaises(RelayStopped):
            ApiAdapter('gemini', 'model', ApiBudget(), key_env='ANTHROPIC_API_KEY', env=ENV)
        self.assertIsNone(NoRedirect().redirect_request(None, None, 302, '', {}, 'https://evil.invalid'))

    def test_api_revision_approval_and_truncation_use_research_publication_boundary(self):
        fixture = fixtures.ResearchTests()
        fixture.setUp()
        self.addCleanup(fixture.doCleanups)
        budget = ApiBudget(max_calls=4)
        reviews = []
        def author(url, headers, payload, timeout):
            nonce = payload['contents'][0]['parts'][0]['text'].splitlines()[0].split(': ', 1)[1]
            return response('gemini', f'RESEARCH_BEGIN {nonce}\n\n承認対象の全文\n\nRELAY: READY_FOR_REVIEW {nonce}')
        def reviewer(url, headers, payload, timeout):
            nonce = payload['messages'][0]['content'].splitlines()[0].split(': ', 1)[1]
            reviews.append(nonce)
            marker = 'CHANGES_REQUESTED' if len(reviews) == 1 else 'APPROVED'
            return response('anthropic', f'RESEARCH_BEGIN {nonce}\n\n点検した\n\nRELAY: {marker} {nonce}')
        adapters = {CHATGPT: ApiAdapter('gemini', 'model', budget, env=ENV, transport=author),
                    CLAUDE_CHAT: ApiAdapter('anthropic', 'model', budget, env=ENV, transport=reviewer)}
        relay = ResearchRelay(fixture.store, fixture.case_id, adapters, fixture.token, stamp='api-integration')
        output = relay.run('全文の修正と再レビュー')
        self.assertEqual(output.read_text(encoding='utf-8'), '承認対象の全文\n')
        events = (relay.run_dir / 'events.jsonl').read_text(encoding='utf-8')
        self.assertIn('gemini（API：model）', events)
        self.assertEqual(sum(json.loads(line)['kind'] == 'api_usage' for line in events.splitlines()), 4)
        for secret in ENV.values():
            self.assertNotIn(secret, events)
        self.assertEqual(budget.used, 4)
        adapters[CHATGPT] = ApiAdapter('gemini', 'model', ApiBudget(), env=ENV,
                                      transport=lambda *a: response('gemini', 'RELAY: READY_FOR_REVIEW fake', finished=False))
        failed = ResearchRelay(fixture.store, fixture.case_id, adapters, fixture.token, stamp='api-truncated')
        with self.assertRaises(RelayStopped):
            failed.run('途切れた稿')
        self.assertFalse((fixture.case / 'outputs/research-api-truncated.md').exists())
        failed_events = [json.loads(line) for line in (failed.run_dir / 'events.jsonl').read_text(encoding='utf-8').splitlines()]
        usage_event = next(e for e in failed_events if e['kind'] == 'api_usage')
        self.assertEqual((usage_event['calls'], usage_event['status'], usage_event['finish_reason']), (1, 'incomplete', 'MAX_TOKENS'))


if __name__ == '__main__':
    unittest.main()
