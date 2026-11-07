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