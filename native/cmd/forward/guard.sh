#!/bin/sh
# Candidate for current/githooks/<name> in an isolated installation.
# Resolve the release once so the guard and the chain use the same tree.
hook=$(basename "$0") || exit 1
case "$hook" in
  pre-commit|pre-merge-commit|prepare-commit-msg|pre-applypatch) op=commit ;;
  pre-push) op=push ;;
  applypatch-msg|commit-msg|post-applypatch|post-checkout|post-commit|post-merge|post-receive|post-rewrite|post-update|pre-auto-gc|pre-rebase|pre-receive|proc-receive|push-to-checkout|update) op=chain ;;
  *) echo "[ai-org] unsupported guard" >&2; exit 1 ;;
esac
hooks=$("$(dirname "$0")/../dev.exe" --git-dir) || exit 1
[ -n "$hooks" ] && [ -f "$hooks/_chain.sh" ] || exit 1
if [ "$op" = chain ]; then
  [ -x "$hooks/$hook" ] || exit 1
  exec "$hooks/$hook" "$@"
fi
home=${hooks%/extensions/dev/githooks}
[ "$home" != "$hooks" ] && [ -x "$home/native/ai-org.exe" ] || exit 1
"$home/native/ai-org.exe" dev git-guard "$op" </dev/null || exit 1
. "$hooks/_chain.sh" || exit 1
ai_org_chain "$hook" "$@"
