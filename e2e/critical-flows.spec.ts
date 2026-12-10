import { test, expect } from '@playwright/test';

test.describe('Critical User Flows', () => {
  test.beforeEach(async ({ page }) => {
    await page.goto('/dashboard');
  });

  test('should display dashboard overview with stats', async ({ page }) => {
    await expect(page.locator('h1')).toContainText('ProxyMesh');
    await expect(page.locator('text=Total Nodes')).toBeVisible();
    await expect(page.locator('text=Active Sessions')).toBeVisible();
    await expect(page.locator('text=Bandwidth (24h)')).toBeVisible();
  });

  test('should navigate to nodes tab and display node list', async ({ page }) => {
    await page.click("button:has-text('Nodes')");
    await expect(page.locator('#nodes')).toBeVisible();
    await expect(page.locator('table')).toBeVisible();
  });

  test('should navigate to health tab and display health scores', async ({ page }) => {
    await page.click("button:has-text('Health')");
    await expect(page.locator('#health')).toBeVisible();
    await expect(page.locator('text=Health Score')).toBeVisible();
  });

  test('should navigate to cooldowns tab', async ({ page }) => {
    await page.click("button:has-text('Cooldowns')");
    await expect(page.locator('#cooldowns')).toBeVisible();
  });

  test('should navigate to subnets tab', async ({ page }) => {
    await page.click("button:has-text('Subnets')");
    await expect(page.locator('#subnets')).toBeVisible();
  });

  test('should navigate to sessions tab', async ({ page }) => {
    await page.click("button:has-text('Sessions')");
    await expect(page.locator('#sessions')).toBeVisible();
  });

  test('should navigate to capacity tab', async ({ page }) => {
    await page.click("button:has-text('Capacity')");
    await expect(page.locator('#capacity')).toBeVisible();
  });

  test('should navigate to users tab', async ({ page }) => {
    await page.click("button:has-text('Users')");
    await expect(page.locator('#users')).toBeVisible();
  });

  test('should navigate to activity tab', async ({ page }) => {
    await page.click("button:has-text('Activity')");
    await expect(page.locator('#activity')).toBeVisible();
  });

  test('should navigate to benchmark tab', async ({ page }) => {
    await page.click("button:has-text('Benchmark')");
    await expect(page.locator('#benchmark')).toBeVisible();
  });

  test('should navigate to referrals tab', async ({ page }) => {
    await page.click("button:has-text('Referrals')");
    await expect(page.locator('#referrals')).toBeVisible();
  });

  test('should navigate to logs tab and display request logs', async ({ page }) => {
    await page.click("button:has-text('Logs')");
    await expect(page.locator('#logs')).toBeVisible();
    await expect(page.locator('table')).toBeVisible();
  });

  test('should navigate to config tab and display configuration', async ({ page }) => {
    await page.click("button:has-text('Config')");
    await expect(page.locator('#config')).toBeVisible();
    await expect(page.locator('pre')).toBeVisible();
  });

  test('should display health tab with node details', async ({ page }) => {
    await page.click("button:has-text('Health')");
    await expect(page.locator('#health')).toBeVisible();
    await expect(page.locator('table')).toBeVisible();
    await expect(page.locator('text=Region')).toBeVisible();
    await expect(page.locator('text=Score')).toBeVisible();
    await expect(page.locator('text=Status')).toBeVisible();
  });

  test('should display logs tab with filtering options', async ({ page }) => {
    await page.click("button:has-text('Logs')");
    await expect(page.locator('#logs')).toBeVisible();
    await expect(page.locator('input[type="date"]')).toBeVisible();
    await expect(page.locator('text=Limit')).toBeVisible();
  });

  test('should display config tab with JSON configuration', async ({ page }) => {
    await page.click("button:has-text('Config')");
    await expect(page.locator('#config')).toBeVisible();
    await expect(page.locator('pre code')).toBeVisible();
  });
});

test.describe('API Health Endpoints', () => {
  test('health endpoint returns 200', async ({ request }) => {
    const response = await request.get('/health');
    expect(response.status()).toBe(200);
    const body = await response.json();
    expect(body.status).toBe('ok');
  });

  test('v1/health endpoint returns 200', async ({ request }) => {
    const response = await request.get('/v1/health');
    expect(response.status()).toBe(200);
  });

  test('v1/metrics endpoint returns 200', async ({ request }) => {
    const response = await request.get('/v1/metrics');
    expect(response.status()).toBe(200);
    const text = await response.text();
    expect(text).toContain('proxymesh_');
  });

  test('web/api/health returns peer health data', async ({ request }) => {
    const response = await request.get('/web/api/health');
    expect(response.status()).toBe(200);
    const body = await response.json();
    expect(Array.isArray(body)).toBeTruthy();
  });

  test('web/api/nodes returns node list', async ({ request }) => {
    const response = await request.get('/web/api/nodes');
    expect(response.status()).toBe(200);
    const body = await response.json();
    expect(Array.isArray(body)).toBeTruthy();
  });
});

test.describe('WebSocket Connection', () => {
  test('WebSocket endpoint is accessible', async ({ page }) => {
    const response = await page.request.get('/ws');
    expect(response.status()).toBe(101);
  });
});