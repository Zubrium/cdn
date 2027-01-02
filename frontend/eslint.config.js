import js from "@eslint/js";

export default [
  js.configs.recommended,
  {
    files: ["**/*.mjs"],
    languageOptions: {
      ecmaVersion: "latest", sourceType: "module",
      globals: { setTimeout: "readonly", clearTimeout: "readonly", AbortController: "readonly" },
    },
  },
];
