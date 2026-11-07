-- dot-agents example: a small team with a strong coordinator and cheap workers.
--
-- There is no per-agent model table: roles were removed. Every subagent uses the
-- defaults below; put role instructions in the delegation prompt, in AGENTS.md,
-- or in a skill instead of trying to configure an agent here.
--
-- Copy to $XDG_CONFIG_HOME/dot-agents/init.lua and validate with
--   DOT_AGENTS_CONFIG=$PWD/examples/init.team.lua dot-agents config check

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
    concurrency = 12, -- subagents running at once (1..64); lower this for a small machine
    maxDepth = 3, -- delegation depth (0..8); keep it small to bound cost
    maxTasks = 512, -- shared task board entries (1..4096)
    idleTimeoutMinutes = 45, -- idle subagent lifetime (1..1440)
    defaultModel = "team/qwen3-coder",
    defaultThinking = "medium",
  },
}
