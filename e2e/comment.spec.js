const { test, expect } = require('@playwright/test');

const MAX_LENGTH = 1200;

// Text like the comments users write, with accents and line breaks
function commentOf(length) {
  const paragraph =
    'A professora explica muito bem, é atenciosa e as provas são justas.\n' +
    'Recomendo a disciplina para quem gosta de programação.\n\n';
  return paragraph.repeat(Math.ceil(length / paragraph.length)).slice(0, length - 1) + '.';
}

const comments = (page) => page.locator('.media-list .media');

test('a comment at the limit is saved', async ({ page }) => {
  // Its line breaks reach the server as two characters each, which used to
  // push it over the size of the database column
  const comment = commentOf(MAX_LENGTH);

  await page.goto('/ver/1');
  await page.getByLabel('Novo Comentário:').fill(comment);
  await expect(page.locator('#comentario-group')).toContainText(`${MAX_LENGTH}/${MAX_LENGTH} caracteres`);
  await expect(page.locator('#comentario-over')).toBeHidden();
  await page.getByRole('button', { name: 'Salvar' }).click();

  await expect(comments(page)).toHaveCount(1);
  await expect(comments(page)).toContainText(comment.slice(0, 60));
  await expect(comments(page)).toContainText(comment.slice(-60));
});

test('a comment over the limit is explained and not sent until shortened', async ({ page }) => {
  await page.goto('/ver/1');
  const before = await comments(page).count();
  const textarea = page.getByLabel('Novo Comentário:');
  const warning = page.locator('#comentario-over');
  let posts = 0;
  page.on('request', (request) => {
    if (request.method() === 'POST') posts++;
  });

  // The whole text stays in the box, for the user to shorten
  const comment = commentOf(2200);
  await textarea.fill(comment);
  await expect(textarea).toHaveValue(comment);
  await expect(page.locator('#comentario-group')).toContainText(`2200/${MAX_LENGTH} caracteres`);
  await expect(warning).toBeVisible();
  await expect(warning).toContainText(`limite de ${MAX_LENGTH} caracteres`);

  await page.getByRole('button', { name: 'Salvar' }).click();
  expect(await textarea.evaluate((element) => element.validity.customError)).toBe(true);
  await expect(textarea).toHaveValue(comment);
  expect(posts).toBe(0);

  await textarea.fill(commentOf(MAX_LENGTH - 100));
  await expect(warning).toBeHidden();
  await page.getByRole('button', { name: 'Salvar' }).click();
  await expect(comments(page)).toHaveCount(before + 1);
});

test('the server refuses a comment over the limit with an explanation', async ({ page }) => {
  await page.goto('/ver/1');
  const before = await comments(page).count();
  const textarea = page.getByLabel('Novo Comentário:');
  await textarea.fill('a'.repeat(MAX_LENGTH + 1));
  // Skip the check made in the browser
  await textarea.evaluate((element) => (element.form.noValidate = true));

  const response = page.waitForResponse((r) => r.url().endsWith('/comment'));
  await page.getByRole('button', { name: 'Salvar' }).click();
  expect((await response).status()).toBe(400);
  await expect(
    page.getByRole('heading', { name: `Comentário muito longo: o limite é de ${MAX_LENGTH} caracteres` }),
  ).toBeVisible();

  await page.goto('/ver/1');
  await expect(comments(page)).toHaveCount(before);
});
