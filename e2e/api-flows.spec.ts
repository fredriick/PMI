import { test, expect } from '@playwright/test';

test.describe('Peer Dashboard Flows', () => {
  test.beforeEach(async ({ page }) => {
    await page.goto('/peer');
  });

  test('should load peer dashboard', async ({ page }) => {
    await expect(page.locator('h1')).toContainText('Peer Dashboard');
  });

  test('should display status tab with connection info', async ({ page }) => {
    await expect(page.locator('text=Status')).toBeVisible();
    await expect(page.locator('text=Node ID')).toBeVisible();
    await expect(page.locator('text=Country')).toBeVisible();
    await expect(page.locator('text=ISP')).toBeVisible();
  });

  test('should display bandwidth tab', async ({ page }) => {
    await page.click("button:has-text('Bandwidth')");
    await expect(page.locator('#bandwidth')).toBeVisible();
    await expect(page.locator('text=Total Bandwidth')).toBeVisible();
  });

  test('should display earnings tab', async ({ page }) => {
    await page.click("button:has-text('Earnings')");
    await expect(page.locator('#earnings')).toBeVisible();
    await expect(page.locator('text=Estimated Earnings')).toBeVisible();
  });

  test('should display settings tab', async ({ page }) => {
    await page.click("button:has-text('Settings')");
    await expect(page.locator('#settings')).toBeVisible();
    await expect(page.locator('text=Node Configuration')).toBeVisible();
  });
});

test.describe('API Key Management', () => {
  test('should create and list API keys', async ({ request }) => {
    const createResponse = await request.post('/api/keys', {
      data: {
        name: 'Test Key',
        scope: 'read',
        ttl_days: 30
      }
    });
    expect(createResponse.status()).toBe(201);
    const keyData = await createResponse.json();
    expect(keyData.key).toBeTruthy();
    expect(keyData.name).toBe('Test Key');

    const listResponse = await request.get('/api/keys');
    expect(listResponse.status()).toBe(200);
    const keys = await listResponse.json();
    expect(Array.isArray(keys)).toBeTruthy();
    expect(keys.length).toBeGreaterThan(0);
  });

  test('should reject invalid scope', async ({ request }) => {
    const response = await request.post('/api/keys', {
      data: {
        name: 'Invalid Key',
        scope: 'invalid_scope'
      }
    });
    expect(response.status()).toBe(400);
  });

  test('should revoke API key', async ({ request }) => {
    const createResponse = await request.post('/api/keys', {
      data: {
        name: 'Key to Revoke',
        scope: 'read'
      }
    });
    const keyData = await createResponse.json();
    const hash = keyData.hash || keyData.key;

    const revokeResponse = await request.delete('/api/keys', {
      data: { hash }
    });
    expect(revokeResponse.status()).toBe(200);
  });

  test('should update API key scope', async ({ request }) => {
    const createResponse = await request.post('/api/keys', {
      data: {
        name: 'Key to Update',
        scope: 'read'
      }
    });
    const keyData = await createResponse.json();
    const hash = keyData.hash || keyData.key;

    const updateResponse = await request.patch(`/api/keys/${hash}`, {
      data: { scope: 'write' }
    });
    expect(updateResponse.status()).toBe(200);
  });
});

test.describe('Node Registration', () => {
  test('should register a new node', async ({ request }) => {
    const response = await request.post('/api/admin/nodes', {
      data: {
        node_id: 'test-node-' + Date.now(),
        node_type: 'residential',
        country: 'US',
        city: 'New York',
        isp: 'Test ISP',
        ip: '192.168.1.100',
        os: 'Linux'
      }
    });
    expect(response.status()).toBe(201);
    const body = await response.json();
    expect(body.status).toBe('success');
    expect(body.node_id).toBeTruthy();
  });

  test('should reject duplicate node registration', async ({ request }) => {
    const nodeId = 'duplicate-node-' + Date.now();
    await request.post('/api/admin/nodes', {
      data: {
        node_id: nodeId,
        node_type: 'residential',
        country: 'US',
        city: 'New York',
        isp: 'Test ISP',
        ip: '192.168.1.101',
        os: 'Linux'
      }
    });

    const response = await request.post('/api/admin/nodes', {
      data: {
        node_id: nodeId,
        node_type: 'residential',
        country: 'US',
        city: 'New York',
        isp: 'Test ISP',
        ip: '192.168.1.102',
        os: 'Linux'
      }
    });
    expect(response.status()).toBe(500);
  });

  test('should get node details', async ({ request }) => {
    const nodeId = 'detail-node-' + Date.now();
    await request.post('/api/admin/nodes', {
      data: {
        node_id: nodeId,
        node_type: 'residential',
        country: 'US',
        city: 'New York',
        isp: 'Test ISP',
        ip: '192.168.1.103',
        os: 'Linux'
      }
    });

    const response = await request.get(`/api/admin/nodes/${nodeId}`);
    expect(response.status()).toBe(200);
    const body = await response.json();
    expect(body.node_id).toBe(nodeId);
  });

  test('should list all nodes', async ({ request }) => {
    const response = await request.get('/api/admin/nodes');
    expect(response.status()).toBe(200);
    const body = await response.json();
    expect(Array.isArray(body)).toBeTruthy();
  });
});

test.describe('Admin Configuration', () => {
  test('should get current configuration', async ({ request }) => {
    const response = await request.get('/api/admin/config');
    expect(response.status()).toBe(200);
    const body = await response.json();
    expect(body.gateway).toBeTruthy();
    expect(body.redis).toBeTruthy();
    expect(body.matchmaker).toBeTruthy();
  });

  test('should update configuration', async ({ request }) => {
    const response = await request.post('/api/admin/config', {
      data: {
        gateway: {
          circuit_breaker_threshold: 10,
          rate_limit_requests: 100
        }
      }
    });
    expect(response.status()).toBe(200);
    const body = await response.json();
    expect(body.applied).toContain('circuit_breaker_threshold');
    expect(body.applied).toContain('rate_limit_requests');
  });

  test('should reject invalid configuration values', async ({ request }) => {
    const response = await request.post('/api/admin/config', {
      data: {
        gateway: {
          port: 70000
        }
      }
    });
    expect(response.status()).toBe(400);
  });
});

test.describe('Webhook Management', () => {
  test('should register a webhook', async ({ request }) => {
    const response = await request.post('/api/admin/webhooks', {
      data: {
        node_id: 'webhook-test-node',
        url: 'http://localhost:9000/webhook',
        events: ['node.heartbeat_failed']
      }
    });
    expect(response.status()).toBe(201);
    const body = await response.json();
    expect(body.node_id).toBe('webhook-test-node');
  });

  test('should list webhooks', async ({ request }) => {
    const response = await request.get('/api/admin/webhooks');
    expect(response.status()).toBe(200);
    const body = await response.json();
    expect(Array.isArray(body)).toBeTruthy();
  });

  test('should get webhooks for specific node', async ({ request }) => {
    const response = await request.get('/api/admin/webhooks/webhook-test-node');
    expect(response.status()).toBe(200);
  });

  test('should clear webhooks for node', async ({ request }) => {
    const response = await request.delete('/api/admin/webhooks/webhook-test-node');
    expect(response.status()).toBe(200);
  });
});