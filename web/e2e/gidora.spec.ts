import { expect, test, type Page } from '@playwright/test'
import { checkPage, open } from './helpers'

const dialog = (page: Page) => page.locator('dialog[open]').last()

test('gidora settings page renders and validates inputs', async ({ page }) => {
  await open(page, '/gidora')
  await expect(page.getByRole('heading', { name: 'Gidora' })).toBeVisible()
  await checkPage(page)

  // Submitting empty settings shows validation errors.
  await page.getByRole('button', { name: 'Save' }).click()
  await expect(page.getByText('Enter a value.')).toHaveCount(3)

  // Generating a webhook secret fills the field and displays it once.
  await page.getByRole('button', { name: 'Generate' }).click()
  await expect(page.getByText(/Copy this secret/)).toBeVisible()
  await checkPage(page)
})

test('incident dialog creates and displays linked Gidora issues', async ({ page }) => {
  await open(page, '/')
  const title = `Gidora UI check ${Date.now()}`
  const incRes = await page.request.post('/api/now/table/incident', {
    data: { short_description: title, description: 'Steps to reproduce' },
    headers: { Origin: new URL(page.url()).origin },
  })
  expect(incRes.status()).toBe(201)
  const incId = (await incRes.json()).result.sys_id as string

  const issues: Record<string, unknown>[] = []
  await page.route(`**/api/servidora/1/gidora/records/incident/${incId}/issues`, async (route) => {
    if (route.request().method() === 'GET') {
      await route.fulfill({
        status: 200,
        contentType: 'application/json',
        body: JSON.stringify({
          configured: true,
          canCreate: true,
          canUnlink: true,
          defaultProject: 'OPS',
          defaultIssueType: 'Bug',
          issues,
        }),
      })
      return
    }
    expect(route.request().method()).toBe('POST')
    const sent = route.request().postDataJSON()
    expect(sent).toEqual({ projectKey: 'OPS', issueType: 'Task', summary: `${title} again`, description: '' })
    const created = {
      id: '01950000000070008000000000000001',
      table: 'incident',
      recordId: incId,
      issueId: '10001',
      issueKey: 'OPS-1',
      projectKey: 'OPS',
      issueType: 'Bug',
      summary: sent.summary,
      statusName: 'In Progress',
      statusCategory: 'indeterminate',
      priorityName: 'High',
      resolutionName: '',
      issueUrl: 'https://gidora.example.com/browse/OPS-1',
      deletedInGidora: false,
      createdBy: 'Ada Bello',
      createdAt: new Date().toISOString(),
      syncedAt: new Date().toISOString(),
    }
    issues.unshift(created)
    await route.fulfill({ status: 201, contentType: 'application/json', body: JSON.stringify(created) })
  })
  await page.route('**/api/servidora/1/gidora/projects', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ projects: [{ id: '100', key: 'OPS', name: 'Operations' }] }),
    }),
  )
  await page.route('**/api/servidora/1/gidora/projects/OPS/issue-types', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/json',
      body: JSON.stringify({ issueTypes: [{ id: '1', name: 'Bug' }, { id: '2', name: 'Task' }] }),
    }),
  )

  await open(page, `/records/incident?open=incident/${incId}`)
  await expect(dialog(page).getByRole('heading', { name: 'Gidora issues' })).toBeVisible()
  await dialog(page).getByRole('button', { name: 'Create Gidora issue' }).click()
  await expect(dialog(page).getByLabel('Project')).toHaveValue('OPS')
  await expect(dialog(page).getByLabel('Issue type')).toHaveValue('Bug')
  await dialog(page).getByLabel('Issue type').selectOption('Task')
  await dialog(page).getByLabel('Summary').fill(`${title} again`)
  await dialog(page).getByLabel('Description').fill('')
  await checkPage(page)

  await dialog(page).getByRole('button', { name: 'Create Gidora issue' }).click()
  const gidora = dialog(page).getByRole('region', { name: 'Gidora issues' })
  await expect(gidora.getByRole('link', { name: 'OPS-1' })).toBeVisible()
  await expect(gidora.getByText('In Progress', { exact: true })).toBeVisible()
  await checkPage(page)
})
