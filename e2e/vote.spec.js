const { test, expect } = require('@playwright/test');

const DISCIPLINE = 'MAC0110 - Introdução à Computação';

// Rates a professor on the discipline's page, in the window "Avaliar" opens,
// and follows "Continuar" to the professor's evaluations. scores maps each
// criterion, in the order of the window, to its stars.
async function vote(page, professor, scores) {
  const row = page.getByRole('row').filter({ hasText: professor });
  await expect(row).toContainText('Sem avaliações');
  await row.getByRole('button', { name: 'Avaliar' }).click();

  const modal = page.locator('.modal.in').filter({ hasText: professor });
  await expect(modal).toBeVisible();
  for (const [index, score] of scores.entries()) {
    await modal.locator('.rating-c').nth(index).locator(`a[data-rating-value="${score}"]`).click();
  }

  const response = page.waitForResponse((r) => r.url().endsWith('/vote-batch'));
  // The windows are marked aria-hidden even when open, so not found by role
  await modal.locator('button[type="submit"]').click();
  expect((await response).status()).toBe(200);

  await expect(page.getByText('Obrigado pelo seu voto!')).toBeVisible();
  await page.locator('#thankYouContinue').click();
}

// The average and number of votes of one criterion on a professor's page
function criterion(page, name) {
  return page.locator('.thumbnail').filter({ has: page.getByRole('heading', { name, exact: true }) });
}

test('vote for a professor of a discipline found by searching', async ({ page }) => {
  await page.goto('/search');
  await page.locator('input[name="pesquisa"]').fill('MAC0110');
  await page.getByRole('button', { name: 'Pesquisar!' }).click();
  await page.getByRole('link', { name: DISCIPLINE }).click();
  await expect(page).toHaveURL(/\/disciplina\/1$/);

  // Avaliação Geral, Didática, Empenho, Relação com os alunos, Dificuldade
  await vote(page, 'Ada Lovelace', [4, 5, 3, 4, 2]);

  await expect(page).toHaveURL(/\/ver\/1$/);
  // Stars count double: the page shows grades out of 10
  await expect(criterion(page, 'Avaliação Geral')).toContainText('8.000');
  await expect(criterion(page, 'Didática')).toContainText('10.000');
  await expect(criterion(page, 'Dificuldade')).toContainText('4.000');
  await expect(criterion(page, 'Dificuldade')).toContainText('Quesito avaliado 1 vezes.');

  // The discipline shows the average of all criteria but difficulty
  await page.goto('/disciplina/1');
  await expect(page.getByRole('row').filter({ hasText: 'Ada Lovelace' })).toContainText('8.00');
});

test('vote for a professor from the discipline page', async ({ page }) => {
  await page.goto('/disciplina/1');
  await expect(page.getByRole('heading', { name: 'Introdução à Computação - MAC0110' })).toBeVisible();

  // Only some of the criteria
  await vote(page, 'Alan Turing', [5, 4]);

  await expect(page).toHaveURL(/\/ver\/2$/);
  await expect(criterion(page, 'Avaliação Geral')).toContainText('10.000');
  await expect(criterion(page, 'Didática')).toContainText('8.000');
  await expect(criterion(page, 'Dificuldade')).toHaveCount(0);

  await page.goto('/disciplina/1');
  await expect(page.getByRole('row').filter({ hasText: 'Alan Turing' })).toContainText('9.00');

  // The window now shows the vote, which a new one would replace
  await page.getByRole('row').filter({ hasText: 'Alan Turing' }).getByRole('button', { name: 'Avaliar' }).click();
  await expect(page.locator('.modal.in')).toContainText('Você já avaliou');
});
