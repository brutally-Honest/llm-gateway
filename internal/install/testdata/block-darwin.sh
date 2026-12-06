# >>> llm-gateway >>>
# Managed by gateway install; `gateway uninstall` removes it. Edits here are overwritten.
case ":$PATH:" in *":$HOME/.local/bin:"*) ;; *) export PATH="$HOME/.local/bin:$PATH" ;; esac
claude() {
  local why
  if [ ! -x "$HOME/.local/bin/gateway" ]; then
    why="gateway binary missing"
  elif why=$("$HOME/.local/bin/gateway" probe -url 'http://127.0.0.1:7197' -token-file '/Users/u/.local/state/llm-gateway/gateway-token' 2>&1 >/dev/null); then
    command claude --settings "$HOME/.config/llm-gateway/claude-settings.json" "$@"
    return
  fi
  echo "llm-gateway: ${why:-identity check failed}, starting plain Claude Code; run gateway doctor" >&2
  ( umask 077; mkdir -p '/Users/u/.local/state/llm-gateway' && date +%s >>'/Users/u/.local/state/llm-gateway/uncaptured-runs' ) 2>/dev/null || :
  command claude "$@"
}
# <<< llm-gateway <<<
