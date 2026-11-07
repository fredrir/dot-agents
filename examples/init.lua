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

local gateway = dotagents.merge({
  api = "openai-completions",
  headers = { ["X-Example"] = "dot-agents" },
}, {
  baseUrl = base_url,
  apiKey = api_key ~= "" and api_key or "$GATEWAY_API_KEY",
  compat = {
    reasoningContent = true,
  },
  models = {
    model("deepseek-v4", "DeepSeek V4", 131072, { "low", "medium", "high" }),
    model("qwen3-coder", "Qwen3 Coder", 262144, { "low", "medium", "high" }),
  },
})

return {
  model = "gateway/deepseek-v4",
  thinking = "high",

  providers = { gateway = gateway },

  subagents = {
    concurrency = 4,
    maxDepth = 2,
    maxTasks = 64,
    idleTimeoutMinutes = 20,
    defaultModel = "gateway/qwen3-coder",
    defaultThinking = "medium",
  },

  display = {
    theme = "dark",
    width = 100,
    compact = false,
    reducedMotion = true,
  },

  keys = {
    agents = { "ctrl+g", "alt+g" },
    preferences = { "ctrl+comma" },
    help = { "?", "h" },
  },
}