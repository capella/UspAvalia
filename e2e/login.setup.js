const { test, expect } = require('@playwright/test');

// Logs in with the token created by ./seed, as if the user had followed the
// link sent by email, and keeps the session for the other tests.
test('log in', async ({ page }) => {
  await page.goto('/auth/magic-link?token=e2e-login-token');
  await expect(page.getByRole('link', { name: 'Sair' })).toBeVisible();
  await page.context().storageState({ path: '.auth/user.json' });
});
