// Lint gate: recommended rules for JavaScript, TypeScript and Astro; Prettier does the formatting.
// TypeScript files are linted with type information. Size and nesting limits work as a ratchet: new code stays
// small and flat. Layering rules keep the site in layers (see .dependency-cruiser.cjs for the TS modules).
import { defineConfig } from 'eslint/config';
import js from '@eslint/js';
import tseslint from 'typescript-eslint';
import astro from 'eslint-plugin-astro';

export default defineConfig(
  { ignores: ['dist/', '.astro/', 'node_modules/', 'coverage/', 'test-results/', 'playwright-report/'] },
  js.configs.recommended,
  tseslint.configs.recommended,
  astro.configs.recommended,
  // Scripts in .astro files appear as virtual files (e.g. Journey.astro/1_1.ts) the type service does not know:
  // they are linted without type information.
  {
    files: ['**/*.ts'],
    ignores: ['**/*.astro/*.ts'],
    extends: [tseslint.configs.recommendedTypeChecked],
    languageOptions: { parserOptions: { projectService: true, tsconfigRootDir: import.meta.dirname } },
  },
  {
    files: ['**/*.ts'],
    rules: {
      complexity: ['error', 20],
      'max-depth': ['error', 4],
      'max-lines': ['error', { max: 400, skipBlankLines: true, skipComments: true }],
      'max-lines-per-function': ['error', { max: 80, skipBlankLines: true, skipComments: true }],
    },
  },
  { files: ['**/*.test.ts', 'e2e/**'], rules: { 'max-lines': 'off', 'max-lines-per-function': 'off' } },
  // The UI goes top down: pages use layouts and components, layouts use components, never the other way round
  {
    files: ['src/layouts/**'],
    rules: {
      'no-restricted-imports': [
        'error',
        { patterns: [{ regex: '(^|/)pages/', message: 'Layouts do not import pages.' }] },
      ],
    },
  },
  {
    files: ['src/components/**'],
    rules: {
      'no-restricted-imports': [
        'error',
        { patterns: [{ regex: '(^|/)(pages|layouts)/', message: 'Components do not import layouts or pages.' }] },
      ],
    },
  },
  // Browser code: scripts in .astro files run in the browser. They import nothing from lib or data (build code)
  // and no Node modules, so every page stays small (bundle gate). Listed after the component rules, because in
  // flat config the last block with the same rule wins.
  {
    files: ['src/**/*.astro/*.ts', 'src/**/*.astro/*.js'],
    rules: {
      'no-restricted-imports': [
        'error',
        {
          patterns: [
            {
              regex: '(^|/)(lib|data|example)/|^node:|^astro:|^yaml$',
              message: 'Browser scripts stay small: nothing from lib, data, example, Node, yaml or astro:*.',
            },
          ],
        },
      ],
    },
  },
  // Config files run in Node
  { files: ['*.{js,mjs}'], languageOptions: { globals: { URL: 'readonly', process: 'readonly' } } },
  {
    files: ['*.cjs'],
    languageOptions: { sourceType: 'commonjs', globals: { module: 'writable', require: 'readonly' } },
  },
);
