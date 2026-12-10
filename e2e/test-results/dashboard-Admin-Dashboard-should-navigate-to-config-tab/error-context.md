# Instructions

- Following Playwright test failed.
- Explain why, be concise, respect Playwright best practices.
- Provide a snippet of code with the fix, if possible.

# Test info

- Name: dashboard.spec.ts >> Admin Dashboard >> should navigate to config tab
- Location: dashboard.spec.ts:27:7

# Error details

```
Error: page.goto: Protocol error (Page.navigate): Cannot navigate to invalid URL
Call log:
  - navigating to "/dashboard", waiting until "load"

```

# Test source

```ts
  1  | import { test, expect } from '@playwright/test';
  2  | 
  3  | test.describe('Admin Dashboard', () => {
  4  |   test.beforeEach(async ({ page }) => {
> 5  |     await page.goto('/dashboard');
     |                ^ Error: page.goto: Protocol error (Page.navigate): Cannot navigate to invalid URL
  6  |   });
  7  | 
  8  |   test('should load dashboard', async ({ page }) => {
  9  |     await expect(page.locator('h1')).toContainText('ProxyMesh');
  10 |   });
  11 | 
  12 |   test('should navigate to nodes tab', async ({ page }) => {
  13 |     await page.click("button:has-text('Nodes')");
  14 |     await expect(page.locator('#nodes')).toBeVisible();
  15 |   });
  16 | 
  17 |   test('should navigate to health tab', async ({ page }) => {
  18 |     await page.click("button:has-text('Health')");
  19 |     await expect(page.locator('#health')).toBeVisible();
  20 |   });
  21 | 
  22 |   test('should navigate to logs tab', async ({ page }) => {
  23 |     await page.click("button:has-text('Logs')");
  24 |     await expect(page.locator('#logs')).toBeVisible();
  25 |   });
  26 | 
  27 |   test('should navigate to config tab', async ({ page }) => {
  28 |     await page.click("button:has-text('Config')");
  29 |     await expect(page.locator('#config')).toBeVisible();
  30 |   });
  31 | });
  32 | 
```