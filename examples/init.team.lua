local api_key = dotagents.env "TEAM_API_KEY"

return {
  model = "team/deepseek-v4",
  thinking = "high",

  providers = {
    team = {
      api = "openai-completions",
      baseUrl = "https://llm.example.com/v1",
      apiKey = api_key ~= "" and api_key or "$TEAM_API_KEY",
      compat = { reasoningContent = true },
      models = {
        { id = "deepseek-v4", name = "DeepSeek V4", contextWindow = 131072, thinking = { "low", "medium", "high" } },
        { id = "qwen3-coder", name = "Qwen3 Coder", contextWindow = 262144, thinking = { "low", "medium", "high" } },
      },
    },
  },

  subagents = {
    concurrency = 12,
    maxDepth = 3,
    maxTasks = 512,
    idleTimeoutMinutes = 45,
    defaultModel = "team/qwen3-coder",
    defaultThinking = "medium",
  },
}