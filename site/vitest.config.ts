// Unit tests for the pure logic (reading fwcheck files and outputs, the zone matrix, the gates) and the guards that
// keep the guide in sync with the Go code and the example consistent. No DOM, no Astro needed.
import { defineConfig } from 'vitest/config';

export default defineConfig({
  test: {
    include: ['src/**/*.test.ts', 'scripts/**/*.test.ts'],
    environment: 'node',
    coverage: {
      provider: 'v8',
      include: ['src/lib/**/*.ts', 'scripts/{bundles,dist}.ts'],
      exclude: ['**/*.test.ts'],
      reporter: [['text', { skipFull: true }], 'text-summary'],
      // Just below the measured value: if coverage drops, the gate fails. When it rises, raise the thresholds.
      thresholds: { statements: 99, branches: 95, functions: 100, lines: 100 },
    },
  },
});
