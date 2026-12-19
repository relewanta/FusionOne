import vue from 'eslint-plugin-vue'
import globals from 'globals'
import tsParser from '@typescript-eslint/parser'
export default [
  { ignores: ['dist/**', 'node_modules/**', 'test-results/**'] },
  ...vue.configs['flat/essential'],
  {
    files: ['**/*.vue'],
    languageOptions: {
      parserOptions: {
        parser: { ts: tsParser },
      },
    },
  },
  {
    files: ['src/**/*.{js,vue}'],
    languageOptions: { globals: globals.browser },
    rules: {
      'vue/multi-word-component-names': 'off',
      'no-unreachable': 'error',
      'no-constant-condition': 'error',
      'no-dupe-args': 'error',
      'no-duplicate-case': 'error',
      'no-undef': 'error',
    },
  },
  {
    files: ['src/features/**/*.{js,vue}', 'src/api/**/*.js', 'src/app/**/*.js'],
    rules: { 'no-unused-vars': ['error', { argsIgnorePattern: '^_' }] },
  },
  {
    files: [
      'src/features/**/*.vue',
      'src/views/DashboardView.vue',
      'src/components/admin/AdminTariffs.vue',
    ],
    rules: { 'vue/no-undef-properties': 'error' },
  },
  {
    files: ['src/api/**/*.js'],
    rules: {
      'no-restricted-imports': [
        'error',
        {
          patterns: [
            {
              group: [
                '@/composables/**',
                '@/views/**',
                '@/features/**',
                '../composables/**',
              ],
              message:
                'API transport must not depend on application UI or session state.',
            },
          ],
        },
      ],
    },
  },
  {
    files: ['src/features/**/components/*.vue'],
    rules: {
      'no-restricted-imports': [
        'error',
        {
          patterns: [
            {
              group: ['@/api', '@/api/**', 'axios'],
              message:
                'Presentational feature components receive data and emit commands; use composables for I/O.',
            },
          ],
        },
      ],
    },
  },
  {
    files: ['*.js', 'tests/**/*.{cjs,js}'],
    languageOptions: { globals: { ...globals.node, ...globals.browser } },
  },
]
