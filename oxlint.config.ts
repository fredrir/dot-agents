import { defineConfig, type OxlintConfig } from "oxlint";

const config: OxlintConfig = {
  plugins: ["typescript", "unicorn", "oxc"],
  categories: {
    correctness: "error",
  },
  rules: {},
  env: {
    builtin: true,
  },
};

export default defineConfig(config);
