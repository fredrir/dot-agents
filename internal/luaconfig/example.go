package luaconfig

// Example is a complete starter init.lua. It is ordinary Lua 5.5: copy it to
// $XDG_CONFIG_HOME/dot-agents/init.lua (or the path passed with --config) and
// edit it. Every field shown here is optional except providers and model, and
// the sections can be built with locals, functions and conditionals.
const Example = `-- dot-agents configuration (Lua 5.5).
--
-- The file is a normal Lua chunk. It must return one table. Use locals,
-- functions, conditionals, comments and the dotagents helper table to build
-- that table; nothing is evaluated twice.
--
-- Run "lua5.5 -e 'assert(loadfile("init.lua"))'" to check syntax without
-- starting the TUI.

-- dotagents.env reads an environment variable and returns "" when it is unset.
-- The apiKey value is passed through unchanged: a literal, $ENV_VAR, or
-- !command. Provider commands run once per provider and children receive the
-- resolved key on stdin.
local api_key = dotagents.env "NTNU_API_KEY"

local function model(id, name, context_window, thinking)
  return {
    id = id,
    name = name,
    contextWindow = context_window,
    thinking = thinking,
  }
end

-- Providers mirror settings.json exactly. api is "openai-responses" or
-- "openai-completions"; baseUrl is required; models need an id. Model ids may
-- contain slashes.
local providers = {
  ntnu = {
    api = "openai-responses",
    baseUrl = "https://llm.example.com/v1",
    apiKey = api_key ~= "" and api_key or "$NTNU_API_KEY",
    headers = {
      ["X-Example"] = "dot-agents",
    },
    compat = {
      -- reasoningContent replays DeepSeek reasoning_content.
      -- encryptedReasoning is for OpenAI with store=false.
      -- maxTokens sends max_tokens instead of max_completion_tokens.
      reasoningContent = true,
    },
    models = {
      model("deepseek-ai/DeepSeek-V4.1-Flash", "DeepSeek V4.1 Flash", 699050, { "low", "high", "max" }),
    },
  },
}

return {
  -- provider/model, exactly as in settings.json.
  model = "ntnu/deepseek-ai/DeepSeek-V4.1-Flash",

  -- off, minimal, low, medium, high, xhigh or max. An empty string means the
  -- provider default.
  thinking = "high",

  providers = providers,

  -- Subagents are the same table settings.json accepts under "subagents":
  -- concurrency, maxDepth, maxTasks, idleTimeoutMinutes, piBinary, kernelBinary,
  -- defaultModel, defaultThinking and defaultExtensions.
  subagents = {
    concurrency = 8,
    maxDepth = 2,
  },

  -- Display preferences live here or in display.json. A display section is a
  -- complete replacement for display.json; leave it out to keep display.json.
  -- theme is "auto", "dark" or "light"; width 0 follows the terminal, and
  -- other widths are clamped to 60..200.
  display = {
    theme = "auto",
    width = 0,
    compact = false,
    reducedMotion = false,
    thinking = true,
    tools = false,
    notifications = true,
  },

  -- Keymap overrides. Action names and key spelling are the same as
  -- display.json: an action's list replaces its defaults, and an empty list
  -- disables the action. These keys override display.keybindings.
  keys = {
    send = { "enter" },
    -- alt+enter queues the message for the running turn instead of inserting a
    -- newline; alt+up recalls the newest queued message.
    newline = { "shift+enter", "ctrl+j" },
    help = { "?", "h" },
  },
}`
