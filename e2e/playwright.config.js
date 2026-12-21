const { defineConfig, devices } = require('@playwright/test');

const baseURL = 'http://127.0.0.1:8089';

module.exports = defineConfig({
  testDir: '.',
  // The tests share one server and one database
  workers: 1,
  forbidOnly: !!process.env.CI,
  reporter: process.env.CI ? [['github'], ['list']] : 'list',
  use: { baseURL },
  projects: [
    { name: 'login', testMatch: 'login.setup.js' },
    {
      name: 'chromium',
      use: { ...devices['Desktop Chrome'], storageState: '.auth/user.json' },
      dependencies: ['login'],
    },
  ],
  // The server runs from the repository root, where its templates are
  webServer: {
    command:
      'go run ./e2e/seed e2e/uspavalia.yaml && go run . serve --config e2e/uspavalia.yaml',
    cwd: '..',
    url: baseURL + '/health',
    timeout: 180000,
    reuseExistingServer: !process.env.CI,
  },
});
