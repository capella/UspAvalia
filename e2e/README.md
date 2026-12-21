# End-to-end tests

Playwright tests that drive a real browser against the server and a MySQL
database. They run in GitHub Actions (the `e2e` job in
`.github/workflows/lint.yml`).

To run them locally, from this directory:

```bash
docker compose up -d --wait   # MySQL on 127.0.0.1:3317
npm ci
npx playwright install chromium
npx playwright test           # seeds the database and starts the server
docker compose down
```

`seed/` prepares the database and `uspavalia.yaml` configures the server.
