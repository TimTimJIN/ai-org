"""Fixed administrator-selected research connections. Tool arguments cannot pick URLs or commands."""
import json
import os
import subprocess
import tempfile
import time
from relay import (CHATGPT, CLAUDE_CHAT, CLAUDE, CliAdapter, RelayStopped, find_exe)


class ClaudeText(CliAdapter):
    def __init__(self, folder, timeout):
        super().__init__(CLAUDE, folder, [], timeout)

    def describe(self):
        return "Claude（契約プランCLI・道具なし）"

    def send(self, prompt, role, should_stop=None):
        # No local file, shell, web or MCP tools; no inherited project/user settings.
        command = [str(find_exe(CLAUDE)), "-p", "--output-format", "json", "--tools", "",
                   "--strict-mcp-config", "--mcp-config", '{"mcpServers":{}}', "--setting-sources", "",
                   "--disable-slash-commands", "--no-session-persistence",
                   "--system-prompt", "You produce research text only. Follow the supplied relay format. No tools or local context."]
        result = self.run(command, prompt, should_stop)
        try:
            data = json.loads(result.stdout)
            if result.returncode or data.get("is_error") or not data.get("result"):
                raise ValueError()
            return data["result"]
        except (ValueError, KeyError, TypeError):
            raise RelayStopped("Claude CLI unavailable; no API fallback") from None

    def run(self, command, prompt, should_stop=None):
        # Also drop endpoint overrides: an OAuth token must never be sent to a
        # user-supplied ANTHROPIC_BASE_URL inherited from another workflow.
        env = {k: v for k, v in os.environ.items() if not k.upper().startswith(("ANTHROPIC_", "CLAUDE_CODE_USE_")) and
               k.upper() not in {"CLAUDE_CODE_OAUTH_TOKEN", "OPENAI_API_KEY", "CODEX_API_KEY", "GEMINI_API_KEY", "JIN_STRATEGY_GEMINI_API_KEY"}}
        env["CLAUDE_CODE_DISABLE_AUTO_MEMORY"] = "1"
        env["CLAUDE_CODE_DISABLE_CLAUDE_MDS"] = "1"
        with tempfile.TemporaryFile("w+", encoding="utf-8") as output, tempfile.TemporaryFile("w+", encoding="utf-8") as errors, \
                tempfile.TemporaryFile("w+", encoding="utf-8") as input_file:
            input_file.write(prompt)
            input_file.seek(0)
            proc = subprocess.Popen(command, stdin=input_file, stdout=output, stderr=errors,
                                    cwd=self.project, text=True, encoding="utf-8", env=env,
                                    creationflags=getattr(subprocess, "CREATE_NO_WINDOW", 0))
            try:
                deadline = time.monotonic() + self.timeout
                while proc.poll() is None:
                    if should_stop:
                        should_stop(waiting=True)
                    if time.monotonic() > deadline:
                        raise RelayStopped("Claude CLI timeout; no automatic retry")
                    time.sleep(0.2)
                output.seek(0)
                text = output.read(2 * 1024 * 1024 + 1)
                if len(text) > 2 * 1024 * 1024:
                    raise RelayStopped("Claude CLI output too large")
                return subprocess.CompletedProcess(command, proc.returncode, text, "")
            except BaseException:
                try:
                    if proc.poll() is None:
                        subprocess.run(["taskkill", "/T", "/F", "/PID", str(proc.pid)], capture_output=True, timeout=5)
                except (OSError, subprocess.SubprocessError):
                    pass
                finally:
                    if proc.poll() is None:
                        proc.kill()
                    proc.wait(timeout=5)
                raise


def adapters_for(profile, folder):
    from api_adapter import ApiAdapter, ApiBudget
    timeout = profile.get("turn_minutes", 10) * 60
    budget = ApiBudget(profile.get("max_calls", 4), profile.get("max_input_chars", 50000))
    adapters = {}
    for endpoint, role in ((CHATGPT, "author"), (CLAUDE_CHAT, "reviewer")):
        connection = profile[role]
        if connection["mode"] == "claude-cli":
            adapters[endpoint] = ClaudeText(folder, timeout)
        elif connection["mode"] == "api" and profile.get("allow_paid_api") is True:
            adapters[endpoint] = ApiAdapter(connection["provider"], connection["model"], budget,
                                           key_env=connection.get("key_env"), timeout=timeout,
                                           max_output_tokens=profile.get("max_output_tokens", 4096))
        else:
            raise RelayStopped("Connection unavailable; local operator must explicitly enable a paid API profile")
    for adapter in adapters.values():
        adapter.check()
    return adapters
