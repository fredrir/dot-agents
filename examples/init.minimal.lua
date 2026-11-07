-- Minimal dot-agents configuration (Lua 5.5). Start here.
-- Copy to ~/.config/dot-agents/init.lua and edit the provider below.
return {
  model = "gateway/qwen3-coder",
  providers = {
    gateway = {
      api = "openai-completions",
      baseUrl = "http://127.0.0.1:8080/v1",
      models = { { id = "qwen3-coder" } },
    },
  },
}
