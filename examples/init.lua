-- dot-agents example: a local OpenAI-compatible gateway serving two models.
--
-- Copy to $XDG_CONFIG_HOME/dot-agents/init.lua (without XDG_CONFIG_HOME:
-- ~/.config/dot-agents/init.lua) and edit. Validate without opening the TUI:
--
--   DOT_AGENTS_CONFIG=$PWD/examples/init.lua dot-agents config check
--
-- Lua 5.5 is required. A configuration is code you chose to trust: it has no
-- io, os, require or network access, but dotagents.env can read your whole
-- environment. Keep API keys out of this file; use "$ENV" or "!command".

local api_key = dotagents.env "GATEWAY_API_KEY"

local base_url = dotagents.env "GATEWAY_BASE_URL"
if base_url == "" then
  base_url = "http://127.0.0.1:4000/v1"
end

local function model(id, name, context_window, thinking)
  return {
    id = id,
    name = name,
    contextWindow = context_window,
    thinking = thinking,
  }
end

-- Shared provider fields first; dotagents.merge returns a new table and rejects
-- cyclic references. The env value wins when set, otherwise the "$VAR" spec is
-- resolved by dot-agents at startup.
local gateway = dotagents.merge({
  api = "openai-completions", -- or "openai-responses"
  headers = { ["X-Example"] = "dot-agents" },
}, {
  baseUrl = base_url,
  apiKey = api_key ~= "" and api_key or "$GATEWAY_API_KEY",
  compat = {
    reasoningContent = true, -- replay DeepSeek reasoning_content between turns
  },
  models = {
    model("deepseek-v4", "DeepSeek V4", 131072, { "low", "medium", "high" }),
    model("qwen3-coder", "Qwen3 Coder", 262144, { "low", "medium", "high" }),
  },
})

return {
  model = "gateway/deepseek-v4",
  thinking = "high", -- off, minimal, low, medium, high, xhigh or max

  providers = { gateway = gateway },

  -- Same fields as settings.json under "subagents".
  subagents = {
    concurrency = 4,
    maxDepth = 2,
    maxTasks = 64,
    idleTimeoutMinutes = 20,
    defaultModel = "gateway/qwen3-coder", -- cheaper model for delegated work
    defaultThinking = "medium",
  },

  display = {
    theme = "dark", -- auto follows the terminal
    width = 100, -- 0 follows the terminal; explicit values are clamped to 60..200
    compact = false,
    reducedMotion = true,
  },

  -- An action's list replaces its defaults; {} disables the action.
  keys = {
    agents = { "ctrl+g", "alt+g" },
    preferences = { "ctrl+comma" },
    help = { "?", "h" },
  },
}
